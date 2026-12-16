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
	resp, err := (*x.StatsServiceClient).QueryStats(ctx, &statsService.QueryStatsRequest{
		Pattern: sessionPattern,
		Reset_:  true,
	}, grpc.MaxCallRecvMsgSize(16<<20))
	if err != nil {
		return nil, err
	}
	return parseSessionStats(resp.GetStat()), nil
}

func parseSessionStats(stats []*statsService.Stat) map[string]SessionCounts {
	if len(stats) == 0 || stats[0].Name != sessionPattern+"version" || stats[0].Value != 1 {
		return nil
	}
	users := make(map[string]SessionCounts, len(stats)/2)
	for _, stat := range stats[1:] {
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
