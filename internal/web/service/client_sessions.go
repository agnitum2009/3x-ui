package service

import (
	"slices"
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

// record persists m.pending peaks with one prepared statement per serialized
// transaction. It never locks m.mu because collect already holds m.mu.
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

	emails := make([]string, 0, len(m.pending))
	peakByEmail := make(map[string]int64, len(m.pending))
	for email, peak := range m.pending {
		emails = append(emails, email)
		peakByEmail[email] = peak
	}
	slices.Sort(emails)

	err := runSerializedTx(func(tx *gorm.DB) error {
		stmt, prepErr := tx.Statement.ConnPool.PrepareContext(tx.Statement.Context,
			"UPDATE clients SET session_peak = ? WHERE email = ? AND session_peak < ?")
		if prepErr != nil {
			return prepErr
		}
		defer func() { _ = stmt.Close() }()
		for _, email := range emails {
			peak := peakByEmail[email]
			if _, execErr := stmt.ExecContext(tx.Statement.Context, peak, email, peak); execErr != nil {
				return execErr
			}
		}
		return nil
	})
	if err == nil {
		for _, email := range emails {
			if cur, ok := m.pending[email]; ok && cur <= peakByEmail[email] {
				delete(m.pending, email)
			}
		}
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
