//go:build mygo_mf_threadtime

package main

import (
	"fmt"
	"sync"
	"time"
)

type loginMarker struct {
	ID    uint64
	Stage uint8
	QPC   int64
}

type loginMarkers struct {
	mu            sync.Mutex
	rows          [256]loginMarker
	next          uint64
	used, dropped int
}

func (m *loginMarkers) add(id uint64, stage uint8, qpc int64) uint64 {
	m.mu.Lock()
	defer m.mu.Unlock()
	if id == 0 {
		m.next++
		id = m.next
	}
	if m.used == len(m.rows) || qpc <= 0 {
		m.dropped++
		return id
	}
	m.rows[m.used] = loginMarker{id, stage, qpc}
	m.used++
	return id
}

func loginPhase(raw string) (time.Duration, error) {
	switch raw {
	case "", "0":
		return 0, nil
	case "25":
		return 25 * time.Second, nil
	default:
		return 0, fmt.Errorf("login phase must be 0 or 25 seconds")
	}
}
