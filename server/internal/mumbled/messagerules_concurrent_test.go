package mumbled

import (
	"fmt"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"kallisti.chat/server/internal/msgrules"
)

func TestMessageRulesConcurrentCooldown(t *testing.T) {
	s, err := New(Config{})
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	s.now = func() time.Time { return time.Unix(1000, 0) }
	s.state.Users[1] = &User{Session: 1}
	s.rules = msgrules.Rules{NewMinutes: 10, Words: []string{"blocked"}}
	s.compiled = msgrules.Compile(s.rules)
	var accepted atomic.Int32
	var wg sync.WaitGroup
	start := make(chan struct{})
	for range 32 {
		wg.Go(func() {
			<-start
			if _, err := s.CheckMessage(1, msgrules.Message{Text: "hello", Post: true}); err == nil {
				accepted.Add(1)
			}
		})
	}
	close(start)
	wg.Wait()
	if got := accepted.Load(); got != 1 {
		t.Fatalf("accepted %d posts, want one", got)
	}
}

func TestMessageRulesConcurrentSnapshots(t *testing.T) {
	s, err := New(Config{})
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	s.now = func() time.Time { return time.Unix(1000, 0) }
	s.state.Users[1] = &User{Session: 1}
	makeRules := func(word string) msgrules.Rules {
		return msgrules.Rules{Words: []string{word}, Replacements: []msgrules.Replacement{{Phrase: "hello", With: []string{word}}}}
	}
	picks := 0
	s.pick = func(int) int { picks++; return 0 }
	first, second := makeRules("first"), makeRules("second")
	s.rules, s.compiled = first, msgrules.Compile(first)
	var wg sync.WaitGroup
	wg.Go(func() {
		for i := 0; i < 100; i++ {
			r := first
			if i%2 == 0 {
				r = second
			}
			c := msgrules.Compile(r)
			s.mu.Lock()
			s.rules, s.compiled = r, c
			s.mu.Unlock()
		}
	})
	for range 4 {
		wg.Go(func() {
			for range 100 {
				if _, err := s.CheckMessage(1, msgrules.Message{Text: "hello"}); err != msgrules.ErrWord {
					t.Errorf("mixed snapshot: %v", err)
				}
			}
		})
	}
	wg.Wait()
	if picks != 400 {
		t.Fatalf("picks = %d, want 400", picks)
	}
}

func BenchmarkMessageRulesParallel(b *testing.B) {
	s, err := New(Config{})
	if err != nil {
		b.Fatal(err)
	}
	defer s.Close()
	s.now = func() time.Time { return time.Unix(1000, 0) }
	s.state.Users[1] = &User{Session: 1}
	r := msgrules.Rules{}
	for i := 0; i < 500; i++ {
		r.Words = append(r.Words, fmt.Sprintf("blocked%d", i))
	}
	s.rules, s.compiled = r, msgrules.Compile(r)
	s.now = func() time.Time { return time.Unix(1000, 0) }
	b.ReportAllocs()
	b.ResetTimer()
	b.RunParallel(func(pb *testing.PB) {
		for pb.Next() {
			if _, err := s.CheckMessage(1, msgrules.Message{Text: "a fairly ordinary message with several words"}); err != nil {
				b.Error(err)
			}
		}
	})
}
