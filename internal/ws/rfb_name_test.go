package ws

import (
	"bytes"
	"encoding/binary"
	"testing"
)

// rfbServerInit is a ServerInit: 20 bytes of size and pixel format, then the name.
func rfbServerInit(name string) []byte {
	b := binary.BigEndian.AppendUint32(bytes.Repeat([]byte{7}, 20), uint32(len(name)))
	return append(b, name...)
}

// TestRFBNameFilter: ServerInit's name goes and every other byte passes, however
// the server's bytes are split; a client noVNC never is ends the console.
func TestRFBNameFilter(t *testing.T) {
	t.Parallel()
	const v8, v7, v3, ok = "RFB 003.008\n", "RFB 003.007\n", "RFB 003.003\n", "\x00\x00\x00\x00"
	challenge := string(bytes.Repeat([]byte{9}, 16))
	named, blank := string(rfbServerInit("QEMU (vm100)")), string(rfbServerInit(""))
	// A turn is the client's bytes (c) or the server's (s), in the order they meet the relay.
	type turn struct{ c, s string }
	for name, tc := range map[string]struct {
		turns []turn
		want  string // what the browser is sent; "" for an error
	}{
		"3.8 and VNC authentication, split anywhere": {
			turns: []turn{{s: v8}, {c: v8}, {s: "\x01\x02"}, {c: "\x02"}, {s: challenge}, {c: challenge}, {s: ok},
				{s: named[:22]}, {s: named[22:27]}, {s: named[27:] + "next"}, {s: "later"}},
			want: v8 + "\x01\x02" + challenge + ok + blank + "nextlater",
		},
		"3.3 and VNC authentication": {
			turns: []turn{{s: v8}, {c: v3}, {s: "\x00\x00\x00\x02" + challenge}, {c: challenge}, {s: ok}, {s: named}},
			want:  v8 + "\x00\x00\x00\x02" + challenge + ok + blank,
		},
		"3.7 and no security: no SecurityResult": {
			turns: []turn{{s: v8}, {c: v7 + "\x01"}, {s: "\x01\x01"}, {s: named}},
			want:  v8 + "\x01\x01" + blank,
		},
		"a refusal passes on whole": {
			turns: []turn{{s: v8}, {c: v8}, {s: "\x01\x02"}, {c: "\x02"}, {s: challenge}, {s: "\x00\x00\x00\x01\x00\x00\x00\x02no"}},
			want:  v8 + "\x01\x02" + challenge + "\x00\x00\x00\x01\x00\x00\x00\x02no",
		},
		// QEMU reads 3.5 as 3.3: a filter that read it otherwise would part from the server.
		"a version noVNC never sends":                 {turns: []turn{{s: v8}, {c: "RFB 003.005\n"}}},
		"a security type the server did not offer":    {turns: []turn{{s: v8}, {c: v8}, {s: "\x01\x02"}, {c: "\x01"}, {s: ok}}},
		"a security type noVNC does not use with PVE": {turns: []turn{{s: v8}, {c: v8}, {s: "\x01\x13"}, {c: "\x13"}, {s: "\x00\x02"}}},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			var f rfbNameFilter
			var got []byte
			var err error
			for _, tn := range tc.turns {
				if tn.c != "" {
					err = f.fromClient([]byte(tn.c))
				} else {
					var out []byte
					out, err = f.fromServer([]byte(tn.s))
					got = append(got, out...)
				}
				if err != nil {
					break
				}
			}
			switch {
			case tc.want == "" && err == nil:
				t.Errorf("no error; the browser was sent %q", got)
			case tc.want != "" && (err != nil || string(got) != tc.want):
				t.Errorf("the browser was sent %q (error %v), want %q", got, err, tc.want)
			}
		})
	}
}
