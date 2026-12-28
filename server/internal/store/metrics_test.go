package store

import (
	"path/filepath"
	"testing"
	"time"
)

// openFile opens a database in a file, which is read on its own connections.
func openFile(t *testing.T, path string) *Store {
	t.Helper()
	s, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { s.Close() })
	return s
}

func TestMessagesEver(t *testing.T) {
	path := filepath.Join(t.TempDir(), "k.db")
	s := openFile(t, path)
	check := func(want int64) {
		t.Helper()
		if n, err := s.MessagesEver(); err != nil || n != want {
			t.Fatalf("messages ever: %d %v, want %d", n, err, want)
		}
	}
	if err := s.EnsureChannels([]string{"general"}); err != nil {
		t.Fatal(err)
	}
	cs, _ := s.Channels()
	add := func() int64 {
		t.Helper()
		m, err := s.AddMessage(NewMessage{ChannelID: cs[0].ID, Author: "a", Text: "hi", At: time.Now()})
		if err != nil {
			t.Fatal(err)
		}
		return m.ID
	}
	check(0)
	add()
	newest := add()
	check(2)
	if _, err := s.DeleteMessage(newest); err != nil {
		t.Fatal(err)
	}
	check(2)
	add()
	check(3)
	s.Close()
	s = openFile(t, path)
	check(3)
}

func TestUploadBytes(t *testing.T) {
	s := openFile(t, filepath.Join(t.TempDir(), "k.db"))
	check := func(want int64) {
		t.Helper()
		if n, err := s.UploadBytes(); err != nil || n != want {
			t.Fatalf("upload bytes: %d %v, want %d", n, err, want)
		}
	}
	check(0)
	for key, size := range map[string]int64{"a": 100, "b": 23} {
		if _, err := s.AddUpload(Upload{Key: key, Size: size}, time.Now()); err != nil {
			t.Fatal(err)
		}
	}
	check(123)
}
