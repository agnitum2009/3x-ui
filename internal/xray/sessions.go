package xray

import (
	"context"
	"strings"
	"time"

	statsService "github.com/xtls/xray-core/app/stats/command"
	"google.golang.org/grpc"
)

type SessionCounts struct {
	Active int64 `json:"active"`
	Peak   int64 `json:"peak"`
}

const sessionPattern = "sessions>>>"

func (x *XrayAPI) CollectSessions() (map[string]SessionCounts, error) {
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	// Session counters are live gauges (current active / runtime peak), not
	// accumulating traffic counters, so they must not be reset on poll.
	resp, err := (*x.StatsServiceClient).QueryStats(ctx, &statsService.QueryStatsRequest{
		Pattern: sessionPattern,
		Reset_:  false,
	}, grpc.MaxCallRecvMsgSize(16<<20))
	if err != nil {
		return nil, err
	}
	return parseSessionStats(resp.GetStat()), nil
}

func parseSessionStats(stats []*statsService.Stat) map[string]SessionCounts {
	// Stats arrive in map iteration order, so the version sentinel can be at
	// any position; an unforked core emits no sentinel at all.
	versioned := false
	for _, stat := range stats {
		if stat.Name == sessionPattern+"version" && stat.Value == 1 {
			versioned = true
			break
		}
	}
	if !versioned {
		return nil
	}
	users := make(map[string]SessionCounts, len(stats)/2)
	for _, stat := range stats {
		name, ok := strings.CutPrefix(stat.Name, sessionPattern)
		if !ok {
			continue
		}
		field, email, ok := strings.Cut(name, ">>>")
		if !ok || email == "" {
			continue
		}
		counts := users[email]
		switch field {
		case "active":
			counts.Active = stat.Value
		case "peak":
			counts.Peak = stat.Value
		default:
			continue
		}
		users[email] = counts
	}
	return users
}
