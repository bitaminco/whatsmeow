package whatsmeow

import (
	"context"
	"encoding/binary"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"

	"github.com/coder/websocket"
	"go.mau.fi/libsignal/ecc"

	waBinary "go.mau.fi/whatsmeow/binary"
	"go.mau.fi/whatsmeow/socket"
	"go.mau.fi/whatsmeow/store"
	"go.mau.fi/whatsmeow/types"
	"go.mau.fi/whatsmeow/util/keys"
	waLog "go.mau.fi/whatsmeow/util/log"
)

type memStore struct {
	*store.NoopStore
	lids     map[string]string
	sessions map[string][]byte
}

func (m *memStore) GetManyLIDsForPNs(_ context.Context, pns []types.JID) (map[types.JID]types.JID, error) {
	out := make(map[types.JID]types.JID)
	for _, pn := range pns {
		if lid := m.lids[pn.User]; lid != "" && pn.Server == types.DefaultUserServer {
			out[pn] = types.JID{User: lid, Device: pn.Device, Server: types.HiddenUserServer}
		}
	}
	return out, nil
}
func (m *memStore) GetSession(_ context.Context, addr string) ([]byte, error) {
	return m.sessions[addr], nil
}
func (m *memStore) HasSession(_ context.Context, addr string) (bool, error) {
	return m.sessions[addr] != nil, nil
}
func (m *memStore) GetManySessions(_ context.Context, addrs []string) (map[string][]byte, error) {
	out := make(map[string][]byte)
	for _, addr := range addrs {
		out[addr] = m.sessions[addr]
	}
	return out, nil
}
func (m *memStore) PutSession(_ context.Context, addr string, data []byte) error {
	m.sessions[addr] = data
	return nil
}
func (m *memStore) PutManySessions(_ context.Context, sessions map[string][]byte) error {
	for addr, data := range sessions {
		m.sessions[addr] = data
	}
	return nil
}
func (m *memStore) PutIdentity(context.Context, string, [32]byte) error { return nil }
func (m *memStore) IsTrustedIdentity(context.Context, string, [32]byte) (bool, error) {
	return true, nil
}
func (m *memStore) MigratePNToLID(context.Context, types.JID, types.JID) error { return nil }

// answers every sent node like the server does
type fakeServer struct {
	waLog.Logger
	cli      *Client
	requests [][]types.JID
}

func (f *fakeServer) Debugf(_ string, args ...any) {
	node, ok := args[0].(*waBinary.Node)
	if !ok || node.Tag != "iq" {
		return
	}
	resp := &waBinary.Node{Tag: "iq", Attrs: waBinary.Attrs{"id": node.Attrs["id"], "type": "result"}}
	var jids []types.JID
	var users []waBinary.Node
	var rejected bool
	key := node.GetChildByTag("key")
	for _, user := range key.GetChildren() {
		jid := user.Attrs["jid"].(types.JID)
		jids = append(jids, jid)
		rejected = rejected || jid.Server != types.HiddenUserServer
		identity := keys.NewKeyPair()
		var registration [4]byte
		binary.BigEndian.PutUint32(registration[:], 1)
		users = append(users, waBinary.Node{Tag: "user", Attrs: waBinary.Attrs{"jid": jid}, Content: []waBinary.Node{
			{Tag: "registration", Content: registration[:]},
			{Tag: "type", Content: []byte{ecc.DjbType}},
			{Tag: "identity", Content: identity.Pub[:]},
			preKeyToNode(identity.CreateSignedPreKey(1)),
		}})
	}
	f.requests = append(f.requests, jids)
	resp.Content = []waBinary.Node{{Tag: "list", Content: users}}
	if rejected {
		resp.Attrs["type"] = "error"
		resp.Content = []waBinary.Node{{Tag: "error", Attrs: waBinary.Attrs{"code": "400", "text": "bad-request"}}}
	}
	go f.cli.receiveResponse(context.Background(), resp)
}

func newFakeServerClient(t *testing.T, lids map[string]string) (*Client, *fakeServer) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if conn, err := websocket.Accept(w, r, &websocket.AcceptOptions{InsecureSkipVerify: true}); err == nil {
			for {
				if _, _, err = conn.Read(r.Context()); err != nil {
					return
				}
			}
		}
	}))
	t.Cleanup(srv.Close)
	fs := socket.NewFrameSocket(waLog.Noop, srv.Client())
	fs.URL = "ws" + strings.TrimPrefix(srv.URL, "http")
	if err := fs.Connect(t.Context()); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { fs.Close(0) })
	nh := socket.NewNoiseHandshake()
	nh.Start(socket.NoiseStartPattern, fs.Header)
	ns, err := nh.Finish(fs, func(context.Context, []byte) {}, func(context.Context, *socket.NoiseSocket, bool) {})
	if err != nil {
		t.Fatal(err)
	}

	mem := &memStore{NoopStore: &store.NoopStore{}, lids: lids, sessions: map[string][]byte{}}
	identity := keys.NewKeyPair()
	own := types.JID{User: "910000000000", Device: 14, Server: types.DefaultUserServer}
	cli := NewClient(&store.Device{
		ID: &own, Log: waLog.Noop, IdentityKey: identity, SignedPreKey: identity.CreateSignedPreKey(1), RegistrationID: 1,
		LIDs: mem, Sessions: mem, Identities: mem,
	}, waLog.Noop)
	cli.socket = ns
	fake := &fakeServer{Logger: waLog.Noop, cli: cli}
	cli.sendLog = fake
	return cli, fake
}

// one phone-only or hosted device must not cost the devices with a LID their keys
func TestEncryptFetchesPreKeysByLID(t *testing.T) {
	cli, server := newFakeServerClient(t, map[string]string{"919800000001": "111", "919800000002": "222"})
	device := func(user string, device uint16, server string) types.JID {
		return types.JID{User: user, Device: device, Server: server}
	}
	reachable := []types.JID{
		device("919800000001", 0, types.DefaultUserServer),
		device("919800000001", 47, types.DefaultUserServer),
		device("919800000002", 0, types.DefaultUserServer),
	}
	unreachable := []types.JID{
		device("919800000003", 0, types.DefaultUserServer),
		device("919800000001", 99, types.HostedServer),
	}

	nodes, _, err := cli.encryptMessageForDevices(t.Context(), slices.Concat(reachable, unreachable), "ID", []byte("hi"), nil, waBinary.Attrs{})
	if err != nil {
		t.Fatal(err)
	}
	var sentTo []types.JID
	for _, node := range nodes {
		sentTo = append(sentTo, node.Attrs["jid"].(types.JID))
	}
	// still addressed by phone number, as the status participants must not be mixed
	if !slices.Equal(sentTo, reachable) {
		t.Errorf("encrypted for %v, want %v", sentTo, reachable)
	}
	if len(server.requests) != 2 {
		t.Errorf("requests = %v, want the LIDs and the rest separately", server.requests)
	}
}

// a retry receipt asks for one device by phone number
func TestFetchPreKeysKeyedByGivenJID(t *testing.T) {
	cli, _ := newFakeServerClient(t, map[string]string{"919800000001": "111"})
	known := types.JID{User: "919800000001", Device: 3, Server: types.DefaultUserServer}
	resp, err := cli.fetchPreKeys(t.Context(), []types.JID{known})
	if err != nil || resp[known].bundle == nil {
		t.Errorf("resp = %v, err = %v, want a bundle under %s", resp, err, known)
	}
	unknown := types.NewJID("919800000002", types.DefaultUserServer)
	if _, err = cli.fetchPreKeys(t.Context(), []types.JID{unknown}); err == nil {
		t.Error("want an error when nothing was fetched")
	}
}
