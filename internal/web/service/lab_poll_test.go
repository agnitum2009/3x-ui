package service

import (
	"slices"
	"testing"
	"time"

	"github.com/mhsanaei/3x-ui/v3/internal/database"
	"github.com/mhsanaei/3x-ui/v3/internal/xray"
)

const labSamples = 7

func labMedianNS(vals [labSamples]int64) int64 {
	slices.Sort(vals[:])
	return vals[len(vals)/2]
}

func labMeasure(t *testing.T, label string, op func(int) error) [labSamples]int64 {
	t.Helper()
	var raw [labSamples]int64
	for i := range raw {
		start := time.Now()
		err := op(i)
		raw[i] = time.Since(start).Nanoseconds()
		if err != nil {
			t.Fatalf("%s timed: %v", label, err)
		}
	}
	return raw
}

func TestLabPollCost(t *testing.T) {
	t.Setenv("XUI_DB_TYPE", "sqlite")
	t.Setenv("XUI_DB_DSN", "")
	t.Setenv("XUI_SCALE_DB_PATH", "")
	t.Setenv("XUI_SCALE_TEST", "1")
	t.Setenv("XUI_DB_SYNCHRONOUS", "FULL")
	setupScaleDB(t)
	resetTrafficWriterForTest(t)
	StartTrafficWriter()
	db := database.GetDB()
	ds := seedScaleDataset(t, 100, 1)
	svc := &InboundService{}

	type snap struct{ up, down int64 }
	expected := make(map[string]snap, len(ds.emails))
	for _, email := range ds.emails {
		expected[email] = snap{}
	}
	addExpected := func(cts []*xray.ClientTraffic, mult int64) {
		for _, ct := range cts {
			s := expected[ct.Email]
			expected[ct.Email] = snap{s.up + mult*ct.Up, s.down + mult*ct.Down}
		}
	}
	probe := func() {
		var rows []xray.ClientTraffic
		if err := db.Select("email", "up", "down").Find(&rows).Error; err != nil {
			t.Fatalf("probe read: %v", err)
		}
		if len(rows) != 100 {
			t.Fatalf("probe rows=%d want 100", len(rows))
		}
		for _, row := range rows {
			want, ok := expected[row.Email]
			if !ok {
				t.Fatalf("unexpected email=%s", row.Email)
			}
			if row.Up != want.up || row.Down != want.down {
				t.Fatalf("traffic email=%s up=%d want %d down=%d want %d", row.Email, row.Up, want.up, row.Down, want.down)
			}
		}
	}

	for _, k := range []int{0, 10, 100} {
		var traffics []*xray.Traffic
		var clientTraffics []*xray.ClientTraffic
		if k > 0 {
			traffics, clientTraffics = pollReport(ds, k)
		}
		const warmups = 3
		for range warmups {
			if _, _, err := svc.AddTraffic(traffics, clientTraffics); err != nil {
				t.Fatalf("AddTraffic warmup: %v", err)
			}
		}
		addExpected(clientTraffics, warmups)
		raw := labMeasure(t, "AddTraffic", func(int) error {
			_, _, err := svc.AddTraffic(traffics, clientTraffics)
			return err
		})
		addExpected(clientTraffics, int64(len(raw)))
		probe()
		t.Logf("AddTraffic active=%d raw_ns=%v median_ns=%d", k, raw, labMedianNS(raw))
	}

	usersAt := func(peak int64) map[string]xray.SessionCounts {
		users := make(map[string]xray.SessionCounts, len(ds.emails))
		for _, email := range ds.emails {
			users[email] = xray.SessionCounts{Peak: peak}
		}
		return users
	}
	checkPeaks := func(want int64) {
		var count int64
		if err := db.Table("clients").Where("session_peak = ?", want).Count(&count).Error; err != nil {
			t.Fatalf("count session_peak: %v", err)
		}
		if count != 100 {
			t.Fatalf("session_peak=%d rows=%d want 100", want, count)
		}
	}

	mSame := &sessionMonitor{}
	if err := mSame.record(usersAt(5)); err != nil {
		t.Fatalf("record unchanged warmup: %v", err)
	}
	sameUsers := usersAt(5)
	rawSame := labMeasure(t, "record unchanged", func(int) error { return mSame.record(sameUsers) })
	checkPeaks(5)
	t.Logf("session unchanged raw_ns=%v median_ns=%d", rawSame, labMedianNS(rawSame))

	mInc := &sessionMonitor{}
	if err := mInc.record(usersAt(10)); err != nil {
		t.Fatalf("record increasing warmup: %v", err)
	}
	var incBatch [labSamples]map[string]xray.SessionCounts
	for i := range incBatch {
		incBatch[i] = usersAt(int64(11 + i))
	}
	rawInc := labMeasure(t, "record increasing", func(i int) error { return mInc.record(incBatch[i]) })
	checkPeaks(10 + labSamples)
	t.Logf("session increasing raw_ns=%v median_ns=%d", rawInc, labMedianNS(rawInc))
}
