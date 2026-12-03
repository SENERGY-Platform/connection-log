package controller

import (
	"context"
	"errors"
	"fmt"
	"sort"
	"strconv"
	"strings"
	"time"

	// The runtime image is alpine without tzdata, and the binary is built with CGO_ENABLED=0,
	// so LoadLocation finds no zone database on disk and every configured timezone fails.
	// Embedding it costs about 450 kB and makes the lookup independent of the base image.
	_ "time/tzdata"

	"github.com/SENERGY-Platform/connection-log/pkg/configuration"
	"github.com/SENERGY-Platform/connection-log/pkg/model"
)

var errInvalidQualityConfig = errors.New("invalid connection quality config")

type qualityThresholds struct {
	flapMaxChanges    int
	flapWindow        time.Duration
	workStart         int
	workEnd           int
	daytimeShare      float64
	daytimeMinOutages int
	location          *time.Location
}

func newQualityThresholds(config configuration.Config) (qualityThresholds, error) {
	t := qualityThresholds{
		flapMaxChanges:    int(config.ConnectionQualityFlapMaxChanges),
		daytimeShare:      config.ConnectionQualityDaytimeShare,
		daytimeMinOutages: int(config.ConnectionQualityDaytimeMinOutages),
		location:          time.Local,
	}
	if t.flapMaxChanges == 0 {
		t.flapMaxChanges = configuration.DefaultConnectionQualityFlapMaxChanges
	}
	if t.daytimeShare == 0 {
		t.daytimeShare = configuration.DefaultConnectionQualityDaytimeShare
	}
	if t.daytimeMinOutages == 0 {
		t.daytimeMinOutages = configuration.DefaultConnectionQualityDaytimeMin
	}
	if t.flapMaxChanges < 1 || t.daytimeMinOutages < 1 || t.daytimeShare <= 0 || t.daytimeShare > 1 {
		return t, fmt.Errorf("%w: flap max changes and daytime min outages must be at least 1, daytime share in (0, 1]", errInvalidQualityConfig)
	}
	window := config.ConnectionQualityFlapWindow
	if window == "" {
		window = configuration.DefaultConnectionQualityFlapWindow
	}
	var err error
	if t.flapWindow, err = time.ParseDuration(window); err != nil || t.flapWindow <= 0 {
		return t, fmt.Errorf("%w: flap window %q", errInvalidQualityConfig, window)
	}
	hours := config.ConnectionQualityWorkHours
	if hours == "" {
		hours = configuration.DefaultConnectionQualityWorkHours
	}
	startStr, endStr, ok := strings.Cut(hours, "-")
	start, err1 := strconv.Atoi(startStr)
	end, err2 := strconv.Atoi(endStr)
	if !ok || err1 != nil || err2 != nil || start < 0 || end > 24 || start >= end {
		return t, fmt.Errorf("%w: work hours %q, want e.g. 6-18", errInvalidQualityConfig, hours)
	}
	t.workStart, t.workEnd = start, end
	if config.ConnectionQualityTimezone != "" {
		if t.location, err = time.LoadLocation(config.ConnectionQualityTimezone); err != nil {
			return t, fmt.Errorf("%w: timezone: %v", errInvalidQualityConfig, err)
		}
	}
	return t, nil
}

// timezoneName is the IANA name if configured, else the zone abbreviation at ref.
func (t qualityThresholds) timezoneName(ref time.Time) string {
	if name := t.location.String(); name != "Local" {
		return name
	}
	name, _ := ref.In(t.location).Zone()
	return name
}

func (t qualityThresholds) model() model.ConnectionQualityThresholds {
	return model.ConnectionQualityThresholds{
		FlapMaxChanges:    t.flapMaxChanges,
		FlapWindowSeconds: int64(t.flapWindow / time.Second),
		WorkHoursStart:    t.workStart,
		WorkHoursEnd:      t.workEnd,
		DaytimeShare:      t.daytimeShare,
		DaytimeMinOutages: t.daytimeMinOutages,
	}
}

// GetConnectionQuality evaluates every given device; a device without any history entry is
// included with NoData set instead of being dropped.
func (this *Controller) GetConnectionQuality(ctx context.Context, ids []string, since, until time.Time) (model.ConnectionQualityResult, error) {
	ids = uniqueSorted(ids)
	states := map[string]model.HistoricalStates{}
	if len(ids) > 0 {
		var err error
		states, err = this.QueryHistoricalStatesMap(ctx, model.QueryHistorical{
			QueryBase: model.QueryBase{IDs: ids},
			Since:     since,
			Until:     until,
		})
		if err != nil {
			return model.ConnectionQualityResult{}, err
		}
	}
	return assembleConnectionQuality(ids, states, since, until, this.quality), nil
}

// assembleConnectionQuality emits one entry per id: the history query returns nothing for a device
// without entries, and such a device must not drop out of the result.
func assembleConnectionQuality(ids []string, states map[string]model.HistoricalStates, since, until time.Time, th qualityThresholds) model.ConnectionQualityResult {
	devices := make([]model.ConnectionQuality, 0, len(ids))
	for _, id := range ids {
		devices = append(devices, evaluateConnectionQuality(id, states[id], since, until, th))
	}
	return model.ConnectionQualityResult{
		Since:      since,
		Until:      until,
		Timezone:   th.timezoneName(until),
		Thresholds: th.model(),
		Devices:    devices,
	}
}

func uniqueSorted(ids []string) []string {
	seen := make(map[string]struct{}, len(ids))
	result := make([]string, 0, len(ids))
	for _, id := range ids {
		if _, ok := seen[id]; !ok {
			seen[id] = struct{}{}
			result = append(result, id)
		}
	}
	sort.Strings(result)
	return result
}

// evaluateConnectionQuality uses the period [since, until): the query also returns an entry at
// until, which belongs to the next period, whose prev state it becomes.
func evaluateConnectionQuality(id string, hist model.HistoricalStates, since, until time.Time, th qualityThresholds) model.ConnectionQuality {
	res := model.ConnectionQuality{ID: id}
	states := make([]model.State, 0, len(hist.States))
	for _, s := range hist.States {
		if !s.Time.Before(since) && s.Time.Before(until) {
			states = append(states, s)
		}
	}
	sort.SliceStable(states, func(i, j int) bool { return states[i].Time.Before(states[j].Time) })
	if hist.PrevState == nil && len(states) == 0 {
		res.NoData = true
		return res
	}

	var current *bool
	if hist.PrevState != nil {
		c := hist.PrevState.Connected
		current = &c
	}
	var changeTimes []time.Time
	for _, s := range states {
		if current != nil && *current != s.Connected {
			changeTimes = append(changeTimes, s.Time)
			if !s.Connected {
				res.Outages++
				if h := s.Time.In(th.location).Hour(); h >= th.workStart && h < th.workEnd {
					res.DaytimeOutages++
				}
			}
		}
		c := s.Connected
		current = &c
	}
	res.ConnectedAtEnd = current
	res.Changes = len(changeTimes)
	if res.Changes > 0 {
		last := changeTimes[len(changeTimes)-1].UTC()
		res.LastChange = &last
	}

	// Window of length flapWindow including both ends, anchored at each change.
	for i, j := 0, 0; i < len(changeTimes); i++ {
		for changeTimes[i].Sub(changeTimes[j]) > th.flapWindow {
			j++
		}
		res.FlappingMaxChanges = max(res.FlappingMaxChanges, i-j+1)
	}
	res.Flapping = res.FlappingMaxChanges > th.flapMaxChanges

	if res.Outages > 0 {
		res.DaytimeShare = float64(res.DaytimeOutages) / float64(res.Outages)
	}
	res.DaytimeOnly = res.Outages >= th.daytimeMinOutages && res.DaytimeShare >= th.daytimeShare
	return res
}
