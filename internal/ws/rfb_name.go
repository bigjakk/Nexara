package ws

import (
	"encoding/binary"
	"errors"
	"slices"
	"sync"
	"sync/atomic"
)

// rfbNameFilter takes the desktop name out of a portal console's RFB stream.
// ServerInit carries it, and QEMU's is "QEMU (<VM name>)", or "QEMU (vm<VMID>)"
// for a VM with no name: the guest's id on the host, which a customer is never
// told. The filter follows the handshake as noVNC speaks it to QEMU and to
// vncterm (RFB 3.3, 3.7 or 3.8; no security, or VNC authentication), sends
// ServerInit on with an empty name, then passes everything through. Anything
// else is an error that ends the console: a looser reading could part from the
// server's own and let the name through.
type rfbNameFilter struct {
	done atomic.Bool // ServerInit has gone by

	mu     sync.Mutex
	client []byte // the client's first 13 bytes: its version, then (3.7, 3.8) its security type
	minor  int    // the client's version: 3, 7 or 8; 0 until it is in

	step  rfbStep // what the server is sending
	left  int     // its bytes still to come; at 0, decide sets up the next step
	value []byte  // its bytes so far, for a step whose value decides the next
	types []byte  // the security types the server offered (3.7, 3.8)
}

// rfbStep is a part of the server's side of the handshake.
type rfbStep int

const (
	rfbVersion      rfbStep = iota // ProtocolVersion, 12 bytes
	rfbSecurity                    // 3.3: the security type, 4 bytes; 3.7, 3.8: how many it offers, 1 byte
	rfbTypes                       // the types it offers
	rfbChosen                      // what follows the client's choice, decided at its first byte
	rfbChallenge                   // VNC authentication's challenge, 16 bytes
	rfbResult                      // SecurityResult, 4 bytes
	rfbReasonLength                // a refusal's reason: its length, 4 bytes, then
	rfbReason                      // its text
	rfbInit                        // ServerInit up to the name: size and pixel format, 20 bytes
	rfbNameLength                  // the name's length, 4 bytes: sent on as 0
	rfbName                        // the name: dropped
)

// rfbClientVersions are the versions noVNC answers with, each read the same by
// QEMU and by LibVNCServer (vncterm).
var rfbClientVersions = map[string]int{"RFB 003.003\n": 3, "RFB 003.007\n": 7, "RFB 003.008\n": 8}

// fromClient reads msg, the browser's next bytes, before they go on to the server.
func (f *rfbNameFilter) fromClient(msg []byte) error {
	if f.done.Load() {
		return nil
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	if n := 13 - len(f.client); n > 0 {
		f.client = append(f.client, msg[:min(n, len(msg))]...)
	}
	if f.minor == 0 && len(f.client) >= 12 {
		minor, ok := rfbClientVersions[string(f.client[:12])]
		if !ok {
			return errors.New("the client's RFB version is not one noVNC sends")
		}
		f.minor = minor
	}
	return nil
}

// fromServer is what goes on to the browser of msg, the server's next bytes.
func (f *rfbNameFilter) fromServer(msg []byte) ([]byte, error) {
	if f.done.Load() {
		return msg, nil
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	out := make([]byte, 0, len(msg))
	for len(msg) > 0 && !f.done.Load() {
		if f.left == 0 {
			if err := f.decide(); err != nil {
				return nil, err
			}
		}
		n := min(f.left, len(msg))
		part := msg[:n]
		msg, f.left = msg[n:], f.left-n
		if f.step != rfbNameLength && f.step != rfbName {
			out = append(out, part...)
		}
		switch f.step {
		case rfbSecurity, rfbTypes, rfbResult, rfbReasonLength, rfbNameLength:
			f.value = append(f.value, part...)
		}
		if f.left == 0 {
			var err error
			if out, err = f.next(out); err != nil {
				return nil, err
			}
		}
	}
	return append(out, msg...), nil
}

// decide sets up a step whose length depends on what the client sent after the
// step before it: its version, or the security type it chose.
func (f *rfbNameFilter) decide() error {
	switch f.step {
	case rfbVersion:
		f.left = 12
	case rfbSecurity:
		switch f.minor {
		case 0:
			return errors.New("the RFB server went on before the client's version")
		case 3:
			f.left = 4
		default:
			f.left = 1
		}
	case rfbChosen:
		if len(f.client) < 13 {
			return errors.New("the RFB server went on before the client's security type")
		}
		chose := f.client[12]
		switch {
		case !slices.Contains(f.types, chose):
			return errors.New("the client chose a security type the server did not offer")
		case chose == 2:
			f.step, f.left = rfbChallenge, 16
		case chose == 1 && f.minor == 8:
			f.step, f.left = rfbResult, 4
		case chose == 1:
			f.step, f.left = rfbInit, 20
		default:
			return errors.New("the client chose a security type noVNC does not use with Proxmox")
		}
	default:
		return errors.New("no length for this part of the RFB handshake")
	}
	return nil
}

// next ends the step the server has just finished and sets up the one after it.
func (f *rfbNameFilter) next(out []byte) ([]byte, error) {
	v := f.value
	f.value = nil
	u32 := func() int { return int(binary.BigEndian.Uint32(v)) }
	switch f.step {
	case rfbVersion:
		f.step = rfbSecurity
	case rfbSecurity:
		if f.minor != 3 { // how many types the server offers; none is a refusal
			if v[0] == 0 {
				f.step, f.left = rfbReasonLength, 4
			} else {
				f.step, f.left = rfbTypes, int(v[0])
			}
			break
		}
		switch u32() { // 3.3: the type the server decided on; 0 is a refusal
		case 0:
			f.step, f.left = rfbReasonLength, 4
		case 1:
			f.step, f.left = rfbInit, 20
		case 2:
			f.step, f.left = rfbChallenge, 16
		default:
			return nil, errors.New("the RFB server chose a security type noVNC does not use with Proxmox")
		}
	case rfbTypes:
		f.types, f.step = v, rfbChosen
	case rfbChallenge:
		f.step, f.left = rfbResult, 4
	case rfbResult:
		switch {
		case u32() == 0:
			f.step, f.left = rfbInit, 20
		case f.minor == 8:
			f.step, f.left = rfbReasonLength, 4
		default:
			f.done.Store(true) // refused; the server closes
		}
	case rfbReasonLength:
		f.step, f.left = rfbReason, u32()
		f.done.Store(f.left == 0)
	case rfbInit:
		f.step, f.left = rfbNameLength, 4
	case rfbNameLength:
		out = append(out, 0, 0, 0, 0)
		f.step, f.left = rfbName, u32()
		f.done.Store(f.left == 0)
	case rfbReason, rfbName:
		f.done.Store(true)
	}
	return out, nil
}
