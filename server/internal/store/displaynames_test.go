package store

import (
	"errors"
	"maps"
	"path/filepath"
	"sync"
	"testing"
	"time"
)

func wantDisplayNames(t *testing.T, s *Store, want map[uint32]string) {
	t.Helper()
	if got, err := s.DisplayNames(); err != nil || !maps.Equal(got, want) {
		t.Fatalf("display names %v %v, want %v", got, err, want)
	}
}

func TestDisplayNameChangesAreLimited(t *testing.T) {
	path := filepath.Join(t.TempDir(), "k.db")
	s, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	start := time.UnixMilli(1_800_000_000_000)
	set := func(name string, after time.Duration, want error) {
		t.Helper()
		if err := s.SetDisplayName(4, name, start.Add(after), 2, time.Hour); !errors.Is(err, want) {
			t.Fatalf("%q after %v: %v, want %v", name, after, err, want)
		}
	}
	set("", 0, nil) // nothing to clear
	set("a", 0, nil)
	set("a", 0, nil) // no change
	set("", 0, nil)
	set("b", time.Minute, nil)
	set("b", time.Minute, nil)
	set("c", time.Minute, ErrTooManyChanges)
	wantDisplayNames(t, s, map[uint32]string{4: "b"})
	set("", time.Minute, nil) // always allowed, but no way around the limit
	set("b", time.Minute, ErrTooManyChanges)
	wantDisplayNames(t, s, map[uint32]string{})
	if err := s.SetDisplayName(5, "b", start, 2, time.Hour); err != nil { // names need not be unique
		t.Fatal(err)
	}
	// The limit and the names stay over a restart.
	s.Close()
	if s, err = Open(path); err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	set("c", time.Hour-1, ErrTooManyChanges)
	set("c", time.Hour, nil)
	wantDisplayNames(t, s, map[uint32]string{4: "c", 5: "b"})
	set("d", -time.Minute, nil) // the clock went back
	if err := s.ForgetDisplayName(4); err != nil {
		t.Fatal(err)
	}
	wantDisplayNames(t, s, map[uint32]string{5: "b"})
}

func TestDisplayNamesSetAtTheSameTime(t *testing.T) {
	s, err := Open(filepath.Join(t.TempDir(), "k.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	var wg sync.WaitGroup
	errs := make(chan error, 20)
	for i := range 20 {
		wg.Go(func() { errs <- s.SetDisplayName(4, string(rune('a'+i)), time.UnixMilli(1000), 3, time.Hour) })
	}
	wg.Wait()
	close(errs)
	ok := 0
	for err := range errs {
		if err == nil {
			ok++
		} else if !errors.Is(err, ErrTooManyChanges) {
			t.Fatal(err)
		}
	}
	if names, _ := s.DisplayNames(); ok != 3 || len(names) != 1 {
		t.Fatalf("%d changes, names %v", ok, names)
	}
}

func TestDisplayNamesAreAddedToAnOldDatabase(t *testing.T) {
	path := filepath.Join(t.TempDir(), "old.db")
	s, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.CreateAccount(Account{Name: "alice", PasswordHash: "h", CertPEM: []byte("c"), KeyPEM: []byte("k")}, time.Now(), ""); err != nil {
		t.Fatal(err)
	}
	if _, err := s.db.Exec(`DROP TABLE display_names`); err != nil {
		t.Fatal(err)
	}
	s.Close()
	for i := range 2 {
		if s, err = Open(path); err != nil {
			t.Fatalf("open %d: %v", i, err)
		}
		if acc, err := s.AccountByName("alice"); err != nil || acc.PasswordHash != "h" {
			t.Fatalf("open %d: %+v %v", i, acc, err)
		}
		if i == 0 {
			wantDisplayNames(t, s, map[uint32]string{})
			if err := s.SetDisplayName(4, "Alice", time.Now(), 1, time.Hour); err != nil {
				t.Fatal(err)
			}
		}
		wantDisplayNames(t, s, map[uint32]string{4: "Alice"})
		s.Close()
	}
}
