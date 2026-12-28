package mumbled

import (
	"fmt"
	"testing"

	"kallisti.chat/server/internal/homes"
	"kallisti.chat/server/internal/msgrules"
	"kallisti.chat/server/internal/recording"
	"kallisti.chat/server/internal/stafflog/stafflogtest"
)

func TestStaffLogSettings(t *testing.T) {
	l := newStaffTest(t, "log-settings")
	quality := DefaultQualityLimits()
	quality.MaxFps = 30
	rules := msgrules.Rules{
		NewMinutes:   5,
		Words:        []string{"SECRETS", "SECRETIVE"},
		Domains:      []string{"SECRET.example"},
		Replacements: []msgrules.Replacement{{Phrase: "SECRET", With: []string{"SECRET"}}},
	}
	hosts := homes.Rules{Mode: "block", Hosts: []string{"SECRET.example", "other.example"}}
	name := l.state.Channels[0].Name
	images := l.RandomImageNames()
	settings := []struct {
		action string
		set    func(actor uint32, back bool) error // back: as on a new server
		attrs  []string
	}{
		{"set-server-name", func(a uint32, back bool) error { _, err := l.SetServerName(a, pick(back, name, "New")); return err },
			[]string{"name", "New"}},
		{"set-guests-read-only", func(a uint32, back bool) error { return l.SetGuestsReadOnly(a, !back) }, []string{"on", "true"}},
		{"set-random-image-names", func(a uint32, back bool) error {
			_, err := l.SetRandomImageNames(a, pick(back, images, !images))
			return err
		},
			[]string{"on", fmt.Sprint(!images)}},
		{"set-captcha", func(a uint32, back bool) error { return l.SetCaptcha(a, pick(back, "off", "hard")) }, []string{"level", "hard"}},
		{"set-quality-limits", func(a uint32, back bool) error {
			_, err := l.SetQualityLimits(a, pick(back, DefaultQualityLimits(), quality))
			return err
		}, []string{"limits", fmt.Sprintf("%+v", quality)}},
		{"set-message-rules", func(a uint32, back bool) error {
			_, err := l.SetMessageRules(a, pick(back, msgrules.Rules{}, rules))
			return err
		},
			[]string{"new_minutes", "5", "words", "2", "domains", "1", "replacements", "1"}},
		{"set-home-servers", func(a uint32, back bool) error {
			_, err := l.SetHomeServers(a, pick(back, homes.Rules{}, hosts))
			return err
		},
			[]string{"mode", "block", "count", "2"}},
	}
	plain := dial(t, l.addr, "log-settings-plain")
	plains := stafflogtest.Watch(t, "log-settings-plain")
	for _, c := range settings {
		l.unchanged(c.set(l.admin.session, true))
		l.refused(c.set(plain.session, false))
		l.refused(c.set(0, false)) // gone
		l.logged(c.set(l.admin.session, false), c.action, "server", c.attrs...)
		l.unchanged(c.set(l.admin.session, false))
	}
	plains.None()
	// A setting that cannot be saved is not changed.
	l.failSaves("mumble_meta")
	l.failSaves("mumble_settings")
	for _, c := range settings {
		l.refused(c.set(l.admin.session, true))
	}
}

func pick[T any](first bool, a, b T) T {
	if first {
		return a
	}
	return b
}

func TestStaffLogRecording(t *testing.T) {
	s, addr, _, _ := recordingServer(t, recording.Limits{})
	su := superUser(t, addr)
	lines := stafflogtest.Watch(t, "SuperUser")
	lounge := su.createChannel(0, "Lounge", false)
	for _, c := range []struct {
		action string
		do     func(actor, channel uint32) error
	}{{"start-recording", s.StartRecording}, {"stop-recording", s.StopRecording}} {
		if err := c.do(su.session, lounge); err != nil {
			t.Fatal(err)
		}
		lines.Want("action", c.action, "by_id", "0", "target", voiceTarget(lounge))
		if c.do(su.session, lounge) == nil {
			t.Fatal("not refused") // recording, or stopped, already
		}
		lines.None()
	}
}
