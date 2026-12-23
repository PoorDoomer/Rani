package web

import (
	"time"

	"github.com/PoorDoomer/Rani/internal/abuse"
)

// recordPost tracks global posting rate for adaptive PoW difficulty.
func (s *Server) recordPost(now time.Time) {
	s.rateMu.Lock()
	s.postWindow = append(s.postWindow, now)
	cutoff := now.Add(-60 * time.Second)
	i := 0
	for i < len(s.postWindow) && s.postWindow[i].Before(cutoff) {
		i++
	}
	if i > 0 {
		s.postWindow = append([]time.Time(nil), s.postWindow[i:]...)
	}
	s.rateMu.Unlock()
}

func (s *Server) currentDifficulty() int {
	s.rateMu.Lock()
	defer s.rateMu.Unlock()
	cutoff := time.Now().Add(-60 * time.Second)
	n := 0
	for _, ts := range s.postWindow {
		if ts.After(cutoff) {
			n++
		}
	}
	return abuse.Scale(3, n, 40)
}

// issuePoW issues a challenge with the current adaptive difficulty.
func (s *Server) issuePoW(now time.Time) abuse.Challenge {
	p := &abuse.PoW{Secret: s.pow.Secret, Difficulty: s.currentDifficulty(), TTL: s.pow.TTL}
	return p.Issue(now)
}
