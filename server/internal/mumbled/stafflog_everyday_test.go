package mumbled

import (
	"fmt"
	"testing"

	"google.golang.org/protobuf/proto"

	"kallisti.chat/server/internal/mumble"
	"kallisti.chat/server/internal/mumble/pb"
	"kallisti.chat/server/internal/stafflog/stafflogtest"
)

func TestStaffLogMovedAndDeletedChannels(t *testing.T) {
	l := newStaffTest(t, "log-channels")
	guest := dial(t, l.addr, "log-channels-guest")
	guests := stafflogtest.Watch(t, "log-channels-guest")
	a, b, temp := l.admin.createChannel(0, "A", false), l.admin.createChannel(0, "B", false), l.admin.createChannel(0, "Temp", true)
	pause()
	edit := func(c *testClient, m *pb.ChannelState) error {
		t.Helper()
		m.ChannelId = proto.Uint32(b)
		c.send(mumble.TypeChannelState, m)
		return c.done()
	}
	remove := func(c *testClient, channel uint32) error {
		t.Helper()
		c.send(mumble.TypeChannelRemove, &pb.ChannelRemove{ChannelId: proto.Uint32(channel)})
		return c.done()
	}
	edit(guest, &pb.ChannelState{Parent: proto.Uint32(a)})
	remove(guest, a)
	guests.None()                                                            // refused
	l.unchanged(edit(l.admin, &pb.ChannelState{Name: proto.String("Beta")})) // names are for everyone to see
	l.logged(edit(l.admin, &pb.ChannelState{Parent: proto.Uint32(a)}), "move-channel", voiceTarget(b), "from", "0", "to", fmt.Sprint(a))
	pause()
	l.unchanged(edit(l.admin, &pb.ChannelState{Parent: proto.Uint32(a)}))
	pause()
	l.unchanged(remove(l.admin, temp))
	l.mu.Lock()
	if l.state.Channels[temp] != nil {
		t.Error("the temporary channel is still there")
	}
	l.mu.Unlock()
	pause()
	l.failSaves("mumble_channels")
	l.logged(remove(l.admin, a), "delete-channel", voiceTarget(a), "count", "2", "saved", "false")
}
