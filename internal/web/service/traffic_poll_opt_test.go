package service

import (
	"encoding/json"
	"slices"
	"testing"
	"time"

	"github.com/mhsanaei/3x-ui/v3/internal/database"
	"github.com/mhsanaei/3x-ui/v3/internal/xray"
)

func setupOptPollDB(t *testing.T) {
	t.Helper()
	t.Setenv("XUI_DB_TYPE", "sqlite")
	t.Setenv("XUI_DB_DSN", "")
	t.Setenv("XUI_DB_SYNCHRONOUS", "FULL")
	t.Setenv("XUI_SCALE_TEST", "1")
	t.Setenv("XUI_SCALE_DB_PATH", "")
	setupScaleDB(t)
	resetTrafficWriterForTest(t)
	StartTrafficWriter()
	t.Cleanup(StopTrafficWriter)
}

func optMedian(arr [7]int64) int64 {
	slices.Sort(arr[:])
	return arr[len(arr)/2]
}

func TestOptPollTrafficBatchExactAccounting(t *testing.T) {
	setupOptPollDB(t)
	svc := &InboundService{}
	db := database.GetDB()
	ds := seedScaleDataset(t, 1200, 3)

	wantClient := map[string][2]int64{}
	var initRows []struct {
		Email string
		Up    int64
		Down  int64
	}
	if err := db.Table("client_traffics").Select("email, up, down").Scan(&initRows).Error; err != nil {
		t.Fatalf("scan initial client_traffics: %v", err)
	}
	for _, r := range initRows {
		wantClient[r.Email] = [2]int64{r.Up, r.Down}
	}
	if len(wantClient) != 1200 {
		t.Fatalf("initial client_traffics count = %d, want 1200", len(wantClient))
	}

	wantInb := map[string][2]int64{}
	var inbRows []struct {
		Tag  string
		Up   int64
		Down int64
	}
	if err := db.Table("inbounds").Select("tag, up, down").Where("node_id IS NULL").Scan(&inbRows).Error; err != nil {
		t.Fatalf("scan initial inbounds: %v", err)
	}
	for _, r := range inbRows {
		wantInb[r.Tag] = [2]int64{r.Up, r.Down}
	}

	applyExpect := func(cts []*xray.ClientTraffic, inboundTr []*xray.Traffic) {
		last := map[string][2]int64{}
		for _, ct := range cts {
			if ct == nil || ct.Email == "" {
				continue
			}
			last[ct.Email] = [2]int64{ct.Up, ct.Down}
		}
		for email, d := range last {
			w, ok := wantClient[email]
			if !ok {
				continue
			}
			if d[0] != 0 {
				w[0] = min(w[0]+d[0], database.TrafficMax)
			}
			if d[1] != 0 {
				w[1] = min(w[1]+d[1], database.TrafficMax)
			}
			wantClient[email] = w
		}
		for _, it := range inboundTr {
			if it == nil || !it.IsInbound {
				continue
			}
			w := wantInb[it.Tag]
			w[0] += it.Up
			w[1] += it.Down
			wantInb[it.Tag] = w
		}
	}

	assertExact := func() {
		t.Helper()
		var rows []struct {
			Email string
			Up    int64
			Down  int64
		}
		if err := db.Table("client_traffics").Select("email, up, down").Scan(&rows).Error; err != nil {
			t.Fatalf("scan client_traffics: %v", err)
		}
		if len(rows) != 1200 {
			t.Fatalf("client_traffics row count = %d, want 1200", len(rows))
		}
		for _, r := range rows {
			w, ok := wantClient[r.Email]
			if !ok {
				t.Fatalf("unexpected email in client_traffics: %q", r.Email)
			}
			if r.Up != w[0] || r.Down != w[1] {
				t.Fatalf("client %q traffic = (%d,%d), want (%d,%d)", r.Email, r.Up, r.Down, w[0], w[1])
			}
		}
		for _, tag := range ds.tags {
			w := wantInb[tag]
			var inb []struct {
				Up   int64
				Down int64
			}
			if err := db.Table("inbounds").Select("up, down").Where("tag = ? AND node_id IS NULL", tag).Scan(&inb).Error; err != nil {
				t.Fatalf("scan inbound %q: %v", tag, err)
			}
			if len(inb) != 1 {
				t.Fatalf("inbound %q rows = %d, want 1", tag, len(inb))
			}
			if inb[0].Up != w[0] || inb[0].Down != w[1] {
				t.Fatalf("inbound %q traffic = (%d,%d), want (%d,%d)", tag, inb[0].Up, inb[0].Down, w[0], w[1])
			}
		}
	}

	// Phase A: 4 polls with 1000 active clients each (multi-chunk batching).
	active := map[string]bool{}
	for i := 0; i < 4; i++ {
		tr, ct := pollReport(ds, 1000)
		for _, c := range ct {
			if c != nil && c.Email != "" {
				active[c.Email] = true
			}
		}
		applyExpect(ct, tr)
		if _, _, err := svc.AddTraffic(tr, ct); err != nil {
			t.Fatalf("AddTraffic phase A: %v", err)
		}
		assertExact()
	}

	idleEmail := ""
	for _, e := range ds.emails {
		if !active[e] {
			idleEmail = e
			break
		}
	}
	if idleEmail == "" {
		t.Fatal("no idle email found among dataset")
	}
	var loVals []int64
	if err := db.Table("client_traffics").Where("email = ?", idleEmail).Pluck("last_online", &loVals).Error; err != nil {
		t.Fatalf("pluck idle last_online: %v", err)
	}
	if len(loVals) != 1 || loVals[0] != 0 {
		t.Fatalf("idle email %q last_online = %v, want 0", idleEmail, loVals)
	}

	// Phase B: edge mix (duplicate email, zero traffic, nil, unknown email).
	dupEmail := ds.emails[1]
	zeroEmail := ""
	for _, e := range ds.emails {
		if active[e] && e != dupEmail {
			zeroEmail = e
			break
		}
	}
	if zeroEmail == "" {
		t.Fatal("no active email available for zero-traffic probe")
	}
	var beforeLo []int64
	if err := db.Table("client_traffics").Where("email = ?", zeroEmail).Pluck("last_online", &beforeLo).Error; err != nil {
		t.Fatalf("pluck zeroEmail last_online before: %v", err)
	}
	if len(beforeLo) != 1 {
		t.Fatalf("zeroEmail %q last_online rows = %d, want 1", zeroEmail, len(beforeLo))
	}
	cts := []*xray.ClientTraffic{
		{Email: dupEmail, Up: 5, Down: 5},
		nil,
		{Email: zeroEmail, Up: 0, Down: 0},
		{Email: dupEmail, Up: 9, Down: 11},
		{Email: "not-in-db@example.test", Up: 50, Down: 60},
	}
	applyExpect(cts, nil)
	if _, _, err := svc.AddTraffic(nil, cts); err != nil {
		t.Fatalf("AddTraffic phase B: %v", err)
	}
	assertExact()
	var afterLo []int64
	if err := db.Table("client_traffics").Where("email = ?", zeroEmail).Pluck("last_online", &afterLo).Error; err != nil {
		t.Fatalf("pluck zeroEmail last_online after: %v", err)
	}
	if len(afterLo) != 1 || afterLo[0] != beforeLo[0] {
		t.Fatalf("zero-traffic email %q last_online changed: before=%v after=%v", zeroEmail, beforeLo, afterLo)
	}

	// Phase C: TrafficMax clamp.
	cEmail := ds.emails[0]
	if err := db.Table("client_traffics").Where("email = ?", cEmail).Update("up", database.TrafficMax-5).Error; err != nil {
		t.Fatalf("set clamp baseline up: %v", err)
	}
	wc := wantClient[cEmail]
	wc[0] = database.TrafficMax - 5
	wantClient[cEmail] = wc
	cts = []*xray.ClientTraffic{{Email: cEmail, Up: 100, Down: 0}}
	applyExpect(cts, nil)
	if _, _, err := svc.AddTraffic(nil, cts); err != nil {
		t.Fatalf("AddTraffic phase C: %v", err)
	}
	assertExact()
	cp := wantClient[cEmail]
	if cp[0] != database.TrafficMax {
		t.Fatalf("expected clamp model value %d, got %d", database.TrafficMax, cp[0])
	}
	var clampVals []int64
	if err := db.Table("client_traffics").Where("email = ?", cEmail).Pluck("up", &clampVals).Error; err != nil {
		t.Fatalf("pluck clamp up: %v", err)
	}
	if len(clampVals) != 1 || clampVals[0] != database.TrafficMax {
		t.Fatalf("clamped up in DB = %v, want %d", clampVals, database.TrafficMax)
	}

	// Phase D: empty-report quota disable is preserved.
	dEmails := ds.emails[500:510]
	for i, e := range dEmails {
		if i < 5 {
			if err := db.Table("client_traffics").Where("email = ?", e).Updates(map[string]any{
				"total": int64(1000),
				"up":    int64(2000),
			}).Error; err != nil {
				t.Fatalf("update depleted email %q: %v", e, err)
			}
			w := wantClient[e]
			w[0] = 2000
			wantClient[e] = w
		} else {
			if err := db.Table("client_traffics").Where("email = ?", e).Updates(map[string]any{
				"total":       int64(0),
				"expiry_time": time.Now().Add(-time.Hour).UnixMilli(),
			}).Error; err != nil {
				t.Fatalf("update expired email %q: %v", e, err)
			}
		}
	}
	if _, _, err := svc.AddTraffic(nil, nil); err != nil {
		t.Fatalf("AddTraffic phase D: %v", err)
	}
	for _, e := range dEmails {
		var ctEnable []bool
		if err := db.Table("client_traffics").Where("email = ?", e).Pluck("enable", &ctEnable).Error; err != nil {
			t.Fatalf("pluck client_traffics enable %q: %v", e, err)
		}
		if len(ctEnable) != 1 || ctEnable[0] {
			t.Fatalf("client_traffics.enable for %q = %v, want false", e, ctEnable)
		}
		var cEnable []bool
		if err := db.Table("clients").Where("email = ?", e).Pluck("enable", &cEnable).Error; err != nil {
			t.Fatalf("pluck clients enable %q: %v", e, err)
		}
		if len(cEnable) != 1 || cEnable[0] {
			t.Fatalf("clients.enable for %q = %v, want false", e, cEnable)
		}
	}
	assertExact()

	// Phase E: delayed-start negative expiry conversion preserved.
	dEmail := ds.emails[600]
	var beforeE []struct {
		Up   int64
		Down int64
	}
	if err := db.Table("client_traffics").Select("up, down").Where("email = ?", dEmail).Scan(&beforeE).Error; err != nil {
		t.Fatalf("scan dEmail before: %v", err)
	}
	if len(beforeE) != 1 {
		t.Fatalf("dEmail %q rows = %d, want 1", dEmail, len(beforeE))
	}
	beforeUp, beforeDown := beforeE[0].Up, beforeE[0].Down
	if err := db.Table("client_traffics").Where("email = ?", dEmail).Update("expiry_time", int64(-3600000)).Error; err != nil {
		t.Fatalf("set negative expiry for %q: %v", dEmail, err)
	}
	cts = []*xray.ClientTraffic{{Email: dEmail, Up: 100, Down: 200}}
	applyExpect(cts, nil)
	if _, _, err := svc.AddTraffic(nil, cts); err != nil {
		t.Fatalf("AddTraffic phase E: %v", err)
	}

	var afterE []struct {
		Up         int64
		Down       int64
		ExpiryTime int64
	}
	if err := db.Table("client_traffics").Select("up, down, expiry_time").Where("email = ?", dEmail).Scan(&afterE).Error; err != nil {
		t.Fatalf("scan dEmail after: %v", err)
	}
	if len(afterE) != 1 {
		t.Fatalf("dEmail %q rows after = %d, want 1", dEmail, len(afterE))
	}
	if afterE[0].Up != beforeUp+100 || afterE[0].Down != beforeDown+200 {
		t.Fatalf("dEmail traffic = (%d,%d), want (%d,%d)", afterE[0].Up, afterE[0].Down, beforeUp+100, beforeDown+200)
	}
	dbExpiry := afterE[0].ExpiryTime
	if dbExpiry <= 0 {
		t.Fatalf("dEmail expiry_time = %d, want positive", dbExpiry)
	}
	target := time.Now().Add(time.Hour).UnixMilli()
	diff := dbExpiry - target
	if diff < 0 {
		diff = -diff
	}
	if diff >= 60000 {
		t.Fatalf("dEmail expiry_time = %d, want within 60s of %d", dbExpiry, target)
	}

	var ids []int
	if err := db.Table("client_inbounds").
		Joins("JOIN clients ON clients.id = client_inbounds.client_id").
		Where("clients.email = ?", dEmail).
		Pluck("client_inbounds.inbound_id", &ids).Error; err != nil {
		t.Fatalf("pluck inbound ids: %v", err)
	}
	if len(ids) == 0 {
		t.Fatalf("no inbound linked to %q", dEmail)
	}
	var settingsVals []string
	if err := db.Table("inbounds").Where("id = ?", ids[0]).Pluck("settings", &settingsVals).Error; err != nil {
		t.Fatalf("pluck inbound settings: %v", err)
	}
	if len(settingsVals) != 1 {
		t.Fatalf("inbound %d settings rows = %d, want 1", ids[0], len(settingsVals))
	}
	var root map[string]any
	if err := json.Unmarshal([]byte(settingsVals[0]), &root); err != nil {
		t.Fatalf("unmarshal inbound settings: %v", err)
	}
	arr, _ := root["clients"].([]any)
	found := false
	for _, item := range arr {
		entry, ok := item.(map[string]any)
		if !ok {
			continue
		}
		em, _ := entry["email"].(string)
		if em != dEmail {
			continue
		}
		found = true
		ev, ok := entry["expiryTime"].(float64)
		if !ok {
			t.Fatalf("client %q expiryTime missing or not numeric in inbound settings: %#v", dEmail, entry["expiryTime"])
		}
		if int64(ev) != dbExpiry {
			t.Fatalf("inbound settings expiryTime = %d, want %d", int64(ev), dbExpiry)
		}
	}
	if !found {
		t.Fatalf("client %q not found in inbound %d settings", dEmail, ids[0])
	}
	assertExact()
}

func TestOptSessionPeakBatchMonotonicAndRetry(t *testing.T) {
	setupOptPollDB(t)
	db := database.GetDB()
	ds := seedScaleDataset(t, 350, 2)

	m := &sessionMonitor{}
	usersAt := func(peak int64) map[string]xray.SessionCounts {
		out := make(map[string]xray.SessionCounts, len(ds.emails))
		for _, e := range ds.emails {
			out[e] = xray.SessionCounts{Peak: peak, Active: 1}
		}
		return out
	}
	optCount := func(where string, args ...any) int64 {
		t.Helper()
		var n int64
		if err := db.Table("clients").Where(where, args...).Count(&n).Error; err != nil {
			t.Fatalf("count clients (%s): %v", where, err)
		}
		return n
	}

	done := make(chan error, 1)
	go func() {
		m.mu.Lock()
		err := m.record(usersAt(50))
		m.mu.Unlock()
		done <- err
	}()
	select {
	case err := <-done:
		if err != nil {
			t.Fatalf("record under lock: %v", err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("record deadlocked under caller m.mu lock")
	}
	if got := optCount("session_peak = ?", 50); got != 350 {
		t.Fatalf("session_peak=50 count = %d, want 350", got)
	}

	lower := make(map[string]xray.SessionCounts, len(ds.emails))
	for i, e := range ds.emails {
		if i%2 == 0 {
			lower[e] = xray.SessionCounts{Peak: 30, Active: 1}
		} else {
			lower[e] = xray.SessionCounts{Peak: 50, Active: 1}
		}
	}
	if err := m.record(lower); err != nil {
		t.Fatalf("record lower/unchanged: %v", err)
	}
	if got := optCount("session_peak = ?", 50); got != 350 {
		t.Fatalf("after lower/unchanged session_peak=50 count = %d, want 350", got)
	}

	sub := make(map[string]xray.SessionCounts, len(ds.emails))
	for i, e := range ds.emails {
		if i < 120 {
			sub[e] = xray.SessionCounts{Peak: 80, Active: 1}
		} else {
			sub[e] = xray.SessionCounts{Peak: 50, Active: 1}
		}
	}
	if err := m.record(sub); err != nil {
		t.Fatalf("record subset increase: %v", err)
	}
	if got := optCount("session_peak = ?", 80); got != 120 {
		t.Fatalf("session_peak=80 count = %d, want 120", got)
	}
	if got := optCount("session_peak = ?", 50); got != 230 {
		t.Fatalf("session_peak=50 count = %d, want 230", got)
	}

	// Failure injection: rename table so the UPDATE fails; pending peaks must be retained.
	renamed := false
	defer func() {
		if renamed {
			_ = db.Exec("ALTER TABLE clients_renamed RENAME TO clients").Error
		}
	}()
	if err := db.Exec("ALTER TABLE clients RENAME TO clients_renamed").Error; err != nil {
		t.Fatalf("rename clients away: %v", err)
	}
	renamed = true
	failed := make(map[string]xray.SessionCounts, len(ds.emails))
	for _, e := range ds.emails {
		failed[e] = xray.SessionCounts{Peak: 95, Active: 1}
	}
	if err := m.record(failed); err == nil {
		t.Fatal("record succeeded with missing clients table, want error")
	}
	if len(m.pending) != 350 {
		t.Fatalf("pending peaks after failed tx = %d, want 350", len(m.pending))
	}
	if err := db.Exec("ALTER TABLE clients_renamed RENAME TO clients").Error; err != nil {
		t.Fatalf("rename clients back: %v", err)
	}
	renamed = false
	if err := m.record(map[string]xray.SessionCounts{ds.emails[0]: {Peak: 95, Active: 1}}); err != nil {
		t.Fatalf("retry record: %v", err)
	}
	if got := optCount("session_peak = ?", 95); got != 350 {
		t.Fatalf("after retry session_peak=95 count = %d, want 350", got)
	}
}

func TestOptPollCostComparable(t *testing.T) {
	setupOptPollDB(t)
	svc := &InboundService{}
	db := database.GetDB()
	ds := seedScaleDataset(t, 100, 1)

	baseUp := map[string]int64{}
	baseDown := map[string]int64{}
	var initRows []struct {
		Email string
		Up    int64
		Down  int64
	}
	if err := db.Table("client_traffics").Select("email, up, down").Scan(&initRows).Error; err != nil {
		t.Fatalf("scan initial client_traffics: %v", err)
	}
	for _, r := range initRows {
		baseUp[r.Email] = r.Up
		baseDown[r.Email] = r.Down
	}
	deltaUp := map[string]int64{}
	deltaDown := map[string]int64{}
	recordCT := func(ct []*xray.ClientTraffic) {
		last := map[string][2]int64{}
		for _, c := range ct {
			if c == nil || c.Email == "" {
				continue
			}
			last[c.Email] = [2]int64{c.Up, c.Down}
		}
		for e, d := range last {
			if _, ok := baseUp[e]; !ok {
				continue
			}
			if d[0] > 0 {
				deltaUp[e] += d[0]
			}
			if d[1] > 0 {
				deltaDown[e] += d[1]
			}
		}
	}

	for _, k := range []int{0, 10, 100} {
		var tr []*xray.Traffic
		var ctArg []*xray.ClientTraffic
		if k > 0 {
			tr, ctArg = pollReport(ds, k)
		}
		call := func() {
			if _, _, err := svc.AddTraffic(tr, ctArg); err != nil {
				t.Fatalf("AddTraffic k=%d: %v", k, err)
			}
		}
		for range 3 {
			call()
			recordCT(ctArg)
		}
		var arr [7]int64
		for i := range 7 {
			start := time.Now()
			call()
			arr[i] = time.Since(start).Nanoseconds()
			recordCT(ctArg)
		}
		t.Logf("Opt AddTraffic active=%d raw_ns=%v median_ns=%d", k, arr, optMedian(arr))
	}

	activeEmail := ""
	idleEmail := ""
	for _, e := range ds.emails {
		if activeEmail == "" && (deltaUp[e] > 0 || deltaDown[e] > 0) {
			activeEmail = e
		}
		if idleEmail == "" && deltaUp[e] == 0 && deltaDown[e] == 0 {
			idleEmail = e
		}
	}
	if activeEmail == "" {
		t.Fatal("no active probe email found")
	}
	checkProbe := func(email string, wantDelta bool) {
		t.Helper()
		var vals []struct {
			Up   int64
			Down int64
		}
		if err := db.Table("client_traffics").Select("up, down").Where("email = ?", email).Scan(&vals).Error; err != nil {
			t.Fatalf("scan traffic for %q: %v", email, err)
		}
		if len(vals) != 1 {
			t.Fatalf("client_traffics rows for %q = %d, want 1", email, len(vals))
		}
		wantU := baseUp[email] + deltaUp[email]
		wantD := baseDown[email] + deltaDown[email]
		if vals[0].Up != wantU || vals[0].Down != wantD {
			t.Fatalf("traffic for %q = (%d,%d), want (%d,%d)", email, vals[0].Up, vals[0].Down, wantU, wantD)
		}
		if wantDelta && deltaUp[email]+deltaDown[email] == 0 {
			t.Fatalf("active probe %q has no accumulated delta", email)
		}
		if !wantDelta && (deltaUp[email] != 0 || deltaDown[email] != 0) {
			t.Fatalf("idle probe %q has accumulated delta", email)
		}
	}
	checkProbe(activeEmail, true)
	if idleEmail != "" {
		checkProbe(idleEmail, false)
	} else {
		t.Log("Opt idle probe skipped: all dataset emails were sampled during measurement")
	}

	countPeak := func(peak int64) int64 {
		t.Helper()
		var n int64
		if err := db.Table("clients").Where("session_peak = ?", peak).Count(&n).Error; err != nil {
			t.Fatalf("count session peaks: %v", err)
		}
		return n
	}
	mk := func(peak int64) map[string]xray.SessionCounts {
		out := make(map[string]xray.SessionCounts, len(ds.emails))
		for _, e := range ds.emails {
			out[e] = xray.SessionCounts{Peak: peak, Active: 1}
		}
		return out
	}

	mSame := &sessionMonitor{}
	for i := 0; i < 3; i++ {
		if err := mSame.record(mk(5)); err != nil {
			t.Fatalf("mSame warmup record: %v", err)
		}
	}
	var sameArr [7]int64
	for i := 0; i < 7; i++ {
		start := time.Now()
		if err := mSame.record(mk(5)); err != nil {
			t.Fatalf("mSame record: %v", err)
		}
		sameArr[i] = time.Since(start).Nanoseconds()
	}
	t.Logf("Opt session unchanged raw_ns=%v median_ns=%d", sameArr, optMedian(sameArr))
	if got := countPeak(5); got != 100 {
		t.Fatalf("session_peak=5 count = %d, want 100", got)
	}

	mInc := &sessionMonitor{}
	for i := 0; i < 2; i++ {
		if err := mInc.record(mk(10)); err != nil {
			t.Fatalf("mInc warmup record: %v", err)
		}
	}
	var incArr [7]int64
	for i := 0; i < 7; i++ {
		start := time.Now()
		if err := mInc.record(mk(int64(11 + i))); err != nil {
			t.Fatalf("mInc record: %v", err)
		}
		incArr[i] = time.Since(start).Nanoseconds()
	}
	t.Logf("Opt session increasing raw_ns=%v median_ns=%d", incArr, optMedian(incArr))
	if got := countPeak(17); got != 100 {
		t.Fatalf("session_peak=17 count = %d, want 100", got)
	}
}
