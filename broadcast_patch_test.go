package whatsmeow

import (
	"context"
	"slices"
	"testing"

	"go.mau.fi/whatsmeow/store"
	"go.mau.fi/whatsmeow/types"
	waLog "go.mau.fi/whatsmeow/util/log"
)

type fakeLIDs struct {
	store.LIDStore
	pn map[types.JID]types.JID
}

func (f fakeLIDs) GetPNForLID(_ context.Context, lid types.JID) (types.JID, error) {
	return f.pn[lid], nil
}

func TestStatusRecipientsToPN(t *testing.T) {
	mappedLID := types.NewJID("111", types.HiddenUserServer)
	unmappedLID := types.NewJID("222", types.HiddenUserServer)
	excludedLID := types.NewJID("333", types.HiddenUserServer)
	mappedPN := types.NewJID("919800000001", types.DefaultUserServer)
	excludedPN := types.NewJID("919800000003", types.DefaultUserServer)
	phone := types.NewJID("919800000002", types.DefaultUserServer)

	cli := &Client{
		Store: &store.Device{LIDs: fakeLIDs{pn: map[types.JID]types.JID{mappedLID: mappedPN, excludedLID: excludedPN}}},
		Log:   waLog.Noop,
	}

	tests := []struct {
		name      string
		list      []types.JID
		blacklist []types.JID
		want      []types.JID
	}{
		{"whitelist of LIDs, unmapped dropped", []types.JID{mappedLID, unmappedLID, phone}, nil, []types.JID{mappedPN, phone}},
		{"same person as LID and phone sent once", []types.JID{mappedLID, mappedPN}, nil, []types.JID{mappedPN}},
		{"excluded by phone, contact stored as LID", []types.JID{excludedLID, phone}, []types.JID{excludedPN}, []types.JID{phone}},
		{"nothing mapped gives an empty list", []types.JID{unmappedLID}, nil, []types.JID{}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			blacklist := make(map[types.JID]struct{})
			for _, jid := range tt.blacklist {
				blacklist[jid] = struct{}{}
			}
			got := cli.statusRecipientsToPN(context.Background(), tt.list, blacklist)
			if !slices.Equal(got, tt.want) {
				t.Fatalf("got %v, want %v", got, tt.want)
			}
			for _, jid := range got {
				if jid.Server != types.DefaultUserServer {
					t.Fatalf("mixed recipients: %v", got)
				}
			}
		})
	}
}
