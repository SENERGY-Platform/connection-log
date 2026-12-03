package controller

import (
	"reflect"
	"sort"
	"testing"
	"time"

	"github.com/SENERGY-Platform/connection-log/pkg/configuration"
	"github.com/SENERGY-Platform/connection-log/pkg/model"
)

var (
	qSince = time.Date(2026, 11, 2, 0, 0, 0, 0, time.UTC)
	qUntil = time.Date(2026, 11, 3, 0, 0, 0, 0, time.UTC)
)

func qThresholds(t *testing.T) qualityThresholds {
	t.Helper()
	th, err := newQualityThresholds(configuration.Config{ConnectionQualityTimezone: "UTC"})
	if err != nil {
		t.Fatal(err)
	}
	return th
}

func st(at time.Time, connected bool) model.State { return model.State{Time: at, Connected: connected} }

// flapStates alternate between connected and disconnected, one per given offset from base.
func flapStates(base time.Time, startConnected bool, offsets ...time.Duration) []model.State {
	var res []model.State
	c := startConnected
	for _, o := range offsets {
		c = !c
		res = append(res, st(base.Add(o), c))
	}
	return res
}

func TestEvaluateConnectionQuality(t *testing.T) {
	th := qThresholds(t)
	noon := qSince.Add(12 * time.Hour)
	night := qSince.Add(2 * time.Hour)
	prevConnected := &model.State{Time: qSince.Add(-time.Hour), Connected: true}
	s := time.Second

	cases := []struct {
		name         string
		hist         model.HistoricalStates
		noData       bool
		changes      int
		connectedEnd *bool
		flapping     bool
		flapMax      int
		daytimeOnly  bool
		outages      int
		daytime      int
	}{
		{name: "no entry at all", noData: true},
		{name: "only entries after the period", hist: model.HistoricalStates{NextState: &model.State{Time: qUntil.Add(time.Hour), Connected: true}}, noData: true},
		{name: "one change", hist: model.HistoricalStates{PrevState: prevConnected, States: []model.State{st(noon, false)}},
			changes: 1, connectedEnd: ptr(false), flapMax: 1, outages: 1, daytime: 1},
		{name: "only prev state, no change", hist: model.HistoricalStates{PrevState: prevConnected},
			connectedEnd: ptr(true)},
		{name: "first entry without prev is baseline, no change", hist: model.HistoricalStates{States: []model.State{st(noon, true)}},
			connectedEnd: ptr(true)},
		{name: "repeated state is no change", hist: model.HistoricalStates{PrevState: prevConnected, States: []model.State{st(noon, true), st(noon.Add(time.Minute), true)}},
			connectedEnd: ptr(true)},
		{name: "flapping just below: 3 changes in 300s", hist: model.HistoricalStates{PrevState: prevConnected, States: flapStates(noon, true, 0, 100*s, 300*s)},
			changes: 3, connectedEnd: ptr(false), flapMax: 3, outages: 2, daytime: 2},
		{name: "flapping just above: 4 changes in 300s", hist: model.HistoricalStates{PrevState: prevConnected, States: flapStates(noon, true, 0, 100*s, 200*s, 300*s)},
			changes: 4, connectedEnd: ptr(true), flapping: true, flapMax: 4, outages: 2, daytime: 2},
		{name: "4 changes, one second outside the window", hist: model.HistoricalStates{PrevState: prevConnected, States: flapStates(noon, true, 0, 100*s, 200*s, 301*s)},
			changes: 4, connectedEnd: ptr(true), flapMax: 3, outages: 2, daytime: 2},
		{name: "outages only at daytime", hist: model.HistoricalStates{PrevState: prevConnected, States: []model.State{
			st(noon, false), st(noon.Add(time.Hour), true), st(noon.Add(2*time.Hour), false), st(noon.Add(3*time.Hour), true), st(noon.Add(4*time.Hour), false)}},
			changes: 5, connectedEnd: ptr(false), flapMax: 1, daytimeOnly: true, outages: 3, daytime: 3},
		{name: "daytime outages below the minimum count", hist: model.HistoricalStates{PrevState: prevConnected, States: []model.State{
			st(noon, false), st(noon.Add(time.Hour), true), st(noon.Add(2*time.Hour), false)}},
			changes: 3, connectedEnd: ptr(false), flapMax: 1, outages: 2, daytime: 2},
		{name: "outages mixed", hist: model.HistoricalStates{PrevState: prevConnected, States: []model.State{
			st(noon, false), st(noon.Add(time.Hour), true), st(night, false), st(night.Add(time.Minute), true), st(noon.Add(3*time.Hour), false)}},
			changes: 5, connectedEnd: ptr(false), flapMax: 2, outages: 3, daytime: 2},
		{name: "change exactly at since counts", hist: model.HistoricalStates{PrevState: prevConnected, States: []model.State{st(qSince, false)}},
			changes: 1, connectedEnd: ptr(false), flapMax: 1, outages: 1},
		{name: "entry exactly at until belongs to the next period", hist: model.HistoricalStates{PrevState: prevConnected, States: []model.State{st(qUntil, false)}},
			connectedEnd: ptr(true)},
		// Each boundary gets its own case. A single case with an outage at 6:00 and one at
		// 18:00 counts one daytime outage either way, so shifting the whole window by an hour
		// would not fail it.
		{name: "work hours: 6:00 is daytime", hist: model.HistoricalStates{PrevState: prevConnected, States: []model.State{
			st(qSince.Add(6*time.Hour), false)}},
			changes: 1, connectedEnd: ptr(false), flapMax: 1, outages: 1, daytime: 1},
		{name: "work hours: 18:00 is not daytime", hist: model.HistoricalStates{PrevState: prevConnected, States: []model.State{
			st(qSince.Add(18*time.Hour), false)}},
			changes: 1, connectedEnd: ptr(false), flapMax: 1, outages: 1, daytime: 0},
		{name: "work hours: 5:00 is not daytime", hist: model.HistoricalStates{PrevState: prevConnected, States: []model.State{
			st(qSince.Add(5*time.Hour), false)}},
			changes: 1, connectedEnd: ptr(false), flapMax: 1, outages: 1, daytime: 0},
		{name: "work hours: 17:00 is daytime", hist: model.HistoricalStates{PrevState: prevConnected, States: []model.State{
			st(qSince.Add(17*time.Hour), false)}},
			changes: 1, connectedEnd: ptr(false), flapMax: 1, outages: 1, daytime: 1},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			got := evaluateConnectionQuality("urn:infai:ses:device:x", c.hist, qSince, qUntil, th)
			if got.NoData != c.noData || got.Changes != c.changes || got.Flapping != c.flapping || got.FlappingMaxChanges != c.flapMax ||
				got.DaytimeOnly != c.daytimeOnly || got.Outages != c.outages || got.DaytimeOutages != c.daytime {
				t.Errorf("got %+v", got)
			}
			if !reflect.DeepEqual(got.ConnectedAtEnd, c.connectedEnd) {
				t.Errorf("connected at end = %v, want %v", deref(got.ConnectedAtEnd), deref(c.connectedEnd))
			}
			if (got.Changes > 0) != (got.LastChange != nil) {
				t.Errorf("last change = %v with %d changes", got.LastChange, got.Changes)
			}
		})
	}
}

func ptr(b bool) *bool { return &b }

func deref(b *bool) any {
	if b == nil {
		return nil
	}
	return *b
}

func TestDaytimeShareBoundary(t *testing.T) {
	th := qThresholds(t)
	// 10 outages on distinct hours, the first `day` between 7:00 and 15:00, the rest between 0:00 and 5:00
	build := func(day int) model.HistoricalStates {
		h := model.HistoricalStates{PrevState: &model.State{Time: qSince.Add(-time.Hour), Connected: true}}
		for i := 0; i < 10; i++ {
			hour := 7 + i
			if i >= day {
				hour = i - day
			}
			at := qSince.Add(time.Duration(hour) * time.Hour)
			h.States = append(h.States, st(at, false), st(at.Add(time.Minute), true))
		}
		sort.Slice(h.States, func(i, j int) bool { return h.States[i].Time.Before(h.States[j].Time) })
		return h
	}
	if got := evaluateConnectionQuality("d", build(9), qSince, qUntil, th); !got.DaytimeOnly || got.DaytimeShare != 0.9 {
		t.Errorf("9 of 10 should be daytime-only: %+v", got)
	}
	if got := evaluateConnectionQuality("d", build(8), qSince, qUntil, th); got.DaytimeOnly {
		t.Errorf("8 of 10 should not be daytime-only: %+v", got)
	}
}

func TestWorkHoursUseTheConfiguredTimezone(t *testing.T) {
	th, err := newQualityThresholds(configuration.Config{ConnectionQualityTimezone: "Europe/Berlin"})
	if err != nil {
		t.Fatal(err)
	}
	// 04:30 UTC is 05:30 in Berlin in winter, 06:30 UTC is 07:30
	prev := &model.State{Time: qSince.Add(-time.Hour), Connected: true}
	h := model.HistoricalStates{PrevState: prev, States: []model.State{
		st(qSince.Add(4*time.Hour+30*time.Minute), false), st(qSince.Add(5*time.Hour), true), st(qSince.Add(6*time.Hour+30*time.Minute), false)}}
	got := evaluateConnectionQuality("d", h, qSince, qUntil, th)
	if got.Outages != 2 || got.DaytimeOutages != 1 {
		t.Errorf("got %+v", got)
	}
	if res := assembleConnectionQuality(nil, nil, qSince, qUntil, th); res.Timezone != "Europe/Berlin" {
		t.Errorf("timezone = %q", res.Timezone)
	}
}

// A device the history query knows nothing about must stay in the result, marked as no data.
func TestAssembleConnectionQualityKeepsDevicesWithoutHistory(t *testing.T) {
	th := qThresholds(t)
	ids := []string{"urn:infai:ses:device:silent", "urn:infai:ses:device:active"}
	states := map[string]model.HistoricalStates{
		"urn:infai:ses:device:active": {States: []model.State{st(qSince.Add(time.Hour), true)}},
	}
	res := assembleConnectionQuality(uniqueSorted(ids), states, qSince, qUntil, th)
	if len(res.Devices) != 2 {
		t.Fatalf("devices = %+v, want both", res.Devices)
	}
	if res.Devices[0].ID != "urn:infai:ses:device:active" || res.Devices[0].NoData {
		t.Errorf("active = %+v", res.Devices[0])
	}
	silent := res.Devices[1]
	if silent.ID != "urn:infai:ses:device:silent" || !silent.NoData || silent.Changes != 0 || silent.ConnectedAtEnd != nil || silent.LastChange != nil {
		t.Errorf("silent = %+v", silent)
	}
}

func TestNewQualityThresholds(t *testing.T) {
	th, err := newQualityThresholds(configuration.Config{})
	if err != nil {
		t.Fatal(err)
	}
	want := model.ConnectionQualityThresholds{FlapMaxChanges: 3, FlapWindowSeconds: 300, WorkHoursStart: 6, WorkHoursEnd: 18, DaytimeShare: 0.9, DaytimeMinOutages: 3}
	if th.model() != want {
		t.Errorf("defaults = %+v, want %+v", th.model(), want)
	}
	for name, cfg := range map[string]configuration.Config{
		"window":    {ConnectionQualityFlapWindow: "soon"},
		"hours":     {ConnectionQualityWorkHours: "18-6"},
		"hours fmt": {ConnectionQualityWorkHours: "day"},
		"timezone":  {ConnectionQualityTimezone: "Mars/Base"},
		"share":     {ConnectionQualityDaytimeShare: 1.5},
	} {
		if _, err := newQualityThresholds(cfg); err == nil {
			t.Errorf("%s: expected error", name)
		}
	}
}
