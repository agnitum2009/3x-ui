package service

import (
	"sync"
	"sync/atomic"
	"time"

	"github.com/mhsanaei/3x-ui/v3/internal/logger"
	"github.com/mhsanaei/3x-ui/v3/internal/xray"
	"gorm.io/gorm"
)

type sessionSample struct {
	at    time.Time
	users map[string]xray.SessionCounts
}

type sessionMonitor struct {
	mu      sync.Mutex
	latest  atomic.Pointer[sessionSample]
	pending map[string]int64
}

var localSessions sessionMonitor

func CurrentSessions() map[string]xray.SessionCounts {
	sample := localSessions.latest.Load()
	if sample == nil || time.Since(sample.at) > 15*time.Second {
		return nil
	}
	return sample.users
}

func (m *sessionMonitor) collect(api *xray.XrayAPI) {
	m.mu.Lock()
	defer m.mu.Unlock()
	users, err := api.CollectSessions()
	if err != nil {
		logger.Debug("Failed to read Xray sessions:", err)
		return
	}
	if users == nil {
		m.latest.Store(nil)
		return
	}
	if err := m.record(users); err != nil {
		logger.Warning("Failed to persist client session peaks:", err)
	}
}

func (m *sessionMonitor) record(users map[string]xray.SessionCounts) error {
	previous := m.latest.Load()
	for email, counts := range users {
		if previous != nil && counts.Peak <= previous.users[email].Peak {
			continue
		}
		if m.pending == nil {
			m.pending = make(map[string]int64)
		}
		m.pending[email] = max(m.pending[email], counts.Peak)
	}
	m.latest.Store(&sessionSample{at: time.Now(), users: users})
	if len(m.pending) == 0 {
		return nil
	}
	err := runSerializedTx(func(tx *gorm.DB) error {
		for email, peak := range m.pending {
			if err := tx.Table("clients").Where("email = ? AND session_peak < ?", email, peak).
				UpdateColumn("session_peak", peak).Error; err != nil {
				return err
			}
		}
		return nil
	})
	if err == nil {
		clear(m.pending)
	}
	return err
}

func flushSessionsBeforeStop() {
	defer localSessions.latest.Store(nil)
	var api xray.XrayAPI
	if err := api.Init(p.GetAPIPort()); err != nil {
		return
	}
	defer api.Close()
	localSessions.collect(&api)
}
