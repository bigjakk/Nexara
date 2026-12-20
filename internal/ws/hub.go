package ws

import (
	"encoding/json"
	"log/slog"
	"sync"
)

const clientSendBuffer = 256

// Hub maintains the set of active clients and broadcasts messages to them.
// All mutable state is confined to a single goroutine (CSP pattern).
type Hub struct {
	// Channels for the event loop.
	registerCh   chan *Client
	unregisterCh chan *Client
	// subscribeCh carries subscribes and unsubscribes both, so the hub applies
	// them in the order they were sent: a re-check that drops a subscription
	// must not be overtaken by the subscribe it followed (Client.recheckSubscriptions).
	subscribeCh chan subscribeReq
	broadcastCh chan broadcastMsg
	roomsCh     chan chan map[string]uint64
	stopCh      chan struct{}

	logger         *slog.Logger
	maxConnections int
	// forgetEmptyRooms drops a room's last message when its last member leaves, and
	// caches nothing for a room with no member: a later subscriber is never replayed
	// a message from before it joined. The portal hub's (NewPortalHub).
	forgetEmptyRooms bool

	// wg tracks the run goroutine for graceful shutdown.
	wg sync.WaitGroup
}

type subscribeReq struct {
	client  *Client
	channel string
	unsub   bool
}

type broadcastMsg struct {
	room    string
	payload json.RawMessage
}

// NewHub creates a new Hub with an optional max connection limit (0 = unlimited).
func NewHub(logger *slog.Logger, maxConnections int) *Hub {
	return &Hub{
		registerCh:     make(chan *Client, 64),
		unregisterCh:   make(chan *Client, 64),
		subscribeCh:    make(chan subscribeReq, 64),
		broadcastCh:    make(chan broadcastMsg, 256),
		roomsCh:        make(chan chan map[string]uint64),
		stopCh:         make(chan struct{}),
		logger:         logger,
		maxConnections: maxConnections,
	}
}

// NewPortalHub creates the hub of the portal's sockets (/ws/portal): a hub of its
// own, so customers hold none of the staff hub's connections, whose rooms are each one
// person's (portal_socket.go) and forget their last message once empty.
func NewPortalHub(logger *slog.Logger, maxConnections int) *Hub {
	h := NewHub(logger, maxConnections)
	h.forgetEmptyRooms = true
	return h
}

// Rooms returns the rooms that have at least one member, each with the generation it
// was created in: a room emptied and joined again between two calls comes back with a
// new one. Asked through the hub's goroutine; nil once the hub has stopped.
func (h *Hub) Rooms() map[string]uint64 {
	reply := make(chan map[string]uint64, 1)
	select {
	case h.roomsCh <- reply:
	case <-h.stopCh:
		return nil
	}
	return <-reply
}

// Run starts the Hub event loop. Call Stop() to shut it down.
func (h *Hub) Run() {
	h.wg.Add(1)
	go h.run()
}

// Stop signals the Hub to shut down and waits for it to finish.
func (h *Hub) Stop() {
	close(h.stopCh)
	h.wg.Wait()
}

// Register adds a client to the hub.
func (h *Hub) Register(c *Client) {
	h.registerCh <- c
}

// Unregister removes a client from the hub.
func (h *Hub) Unregister(c *Client) {
	h.unregisterCh <- c
}

// Subscribe adds a client to a room.
func (h *Hub) Subscribe(c *Client, channel string) {
	h.subscribeCh <- subscribeReq{client: c, channel: channel}
}

// Unsubscribe removes a client from a room.
func (h *Hub) Unsubscribe(c *Client, channel string) {
	h.subscribeCh <- subscribeReq{client: c, channel: channel, unsub: true}
}

// Broadcast sends a message to all clients in a room.
func (h *Hub) Broadcast(room string, payload json.RawMessage) {
	h.broadcastCh <- broadcastMsg{room: room, payload: payload}
}

// hubState holds all mutable state for the hub event loop.
type hubState struct {
	// roomGen is each room's generation (Rooms); gen the last one given.
	roomGen map[string]uint64
	gen     uint64

	clients     map[*Client]struct{}
	rooms       map[string]map[*Client]struct{}
	clientRooms map[*Client]map[string]struct{}
	lastMsg     map[string][]byte
}

func newHubState() *hubState {
	return &hubState{
		clients:     make(map[*Client]struct{}),
		rooms:       make(map[string]map[*Client]struct{}),
		clientRooms: make(map[*Client]map[string]struct{}),
		lastMsg:     make(map[string][]byte),
		roomGen:     make(map[string]uint64),
	}
}

func (h *Hub) run() {
	defer h.wg.Done()

	st := newHubState()

	for {
		select {
		case <-h.stopCh:
			for c := range st.clients {
				h.removeClient(st, c)
			}
			return

		case c := <-h.registerCh:
			if h.maxConnections > 0 && len(st.clients) >= h.maxConnections {
				h.logger.Warn("rejecting client, max connections reached", "client", c.id, "max", h.maxConnections)
				c.closeSend()
				continue
			}
			st.clients[c] = struct{}{}
			h.logger.Debug("client registered", "client", c.id)

		case c := <-h.unregisterCh:
			h.removeClient(st, c)

		case req := <-h.subscribeCh:
			c, channel := req.client, req.channel
			if req.unsub {
				h.unsubscribe(st, c, channel)
				continue
			}
			// Auto-register if not yet registered (handles channel buffering race).
			if _, ok := st.clients[c]; !ok {
				st.clients[c] = struct{}{}
			}
			// Add to room.
			if st.rooms[channel] == nil {
				st.rooms[channel] = make(map[*Client]struct{})
				st.gen++
				st.roomGen[channel] = st.gen
			}
			st.rooms[channel][c] = struct{}{}

			// Track for client.
			if st.clientRooms[c] == nil {
				st.clientRooms[c] = make(map[string]struct{})
			}
			st.clientRooms[c][channel] = struct{}{}

			// Send confirmation.
			h.trySendOrEvict(st, c, newSubscribedMsg(channel))

			// Send last cached message if available.
			if cached, ok := st.lastMsg[channel]; ok {
				h.trySendOrEvict(st, c, cached)
			}

			h.logger.Debug("client subscribed", "client", c.id, "channel", channel)

		case reply := <-h.roomsCh:
			rooms := make(map[string]uint64, len(st.rooms))
			for room := range st.rooms {
				rooms[room] = st.roomGen[room]
			}
			reply <- rooms

		case msg := <-h.broadcastCh:
			data := newDataMsg(msg.room, msg.payload)
			members, ok := st.rooms[msg.room]
			if !ok && h.forgetEmptyRooms {
				continue
			}
			st.lastMsg[msg.room] = data
			if !ok {
				continue
			}
			for c := range members {
				h.trySendOrEvict(st, c, data)
			}
		}
	}
}

// unsubscribe removes c from the room channel.
func (h *Hub) unsubscribe(st *hubState, c *Client, channel string) {
	if members, ok := st.rooms[channel]; ok {
		delete(members, c)
		if len(members) == 0 {
			h.dropRoom(st, channel)
		}
	}
	if subs, ok := st.clientRooms[c]; ok {
		delete(subs, channel)
	}
	h.logger.Debug("client unsubscribed", "client", c.id, "channel", channel)
}

// trySendOrEvict performs a non-blocking send to a client. If the client's
// buffer is full, it is evicted as a slow client with full cleanup.
// Safe to call even if the client was already removed (e.g. evicted by a
// prior trySendOrEvict in the same event-loop iteration).
func (h *Hub) trySendOrEvict(st *hubState, c *Client, data []byte) {
	if _, ok := st.clients[c]; !ok {
		return // Client already removed; send channel is closed.
	}
	select {
	case c.send <- data:
	default:
		h.logger.Warn("evicting slow client", "client", c.id)
		h.removeClient(st, c)
	}
}

// removeClient removes a client from all hub state and closes its send channel.
func (h *Hub) removeClient(st *hubState, c *Client) {
	if _, ok := st.clients[c]; !ok {
		return
	}
	if subs, ok := st.clientRooms[c]; ok {
		for room := range subs {
			if members, ok := st.rooms[room]; ok {
				delete(members, c)
				if len(members) == 0 {
					h.dropRoom(st, room)
				}
			}
		}
		delete(st.clientRooms, c)
	}
	delete(st.clients, c)
	c.closeSend()
	h.logger.Debug("client removed", "client", c.id)
}

// dropRoom forgets a room whose last member left, and its last message on a hub that
// forgets empty rooms.
func (h *Hub) dropRoom(st *hubState, room string) {
	delete(st.rooms, room)
	delete(st.roomGen, room)
	if h.forgetEmptyRooms {
		delete(st.lastMsg, room)
	}
}
