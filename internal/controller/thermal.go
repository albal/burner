package controller

import (
	"context"
	"fmt"
	"time"

	"github.com/albal/burner/internal/profile"
	"github.com/albal/burner/internal/report"
	"github.com/albal/burner/internal/sysroot"
	"github.com/albal/burner/internal/telemetry"
)

// criticalTemperature is why a test was stopped: a sensor reached the
// Profile's critical temperature.
type criticalTemperature struct {
	sensor   report.Temperature
	critical float64
}

func (c criticalTemperature) Error() string {
	name := c.sensor.Chip + " " + c.sensor.Sensor
	if c.sensor.Label != "" {
		name = c.sensor.Chip + " " + c.sensor.Label
	}
	return fmt.Sprintf("critical temperature: %s reached %.1f °C (Profile critical temperature %.1f °C)", name, c.sensor.Celsius, c.critical)
}

// thermalSummary is what watchThermal saw while tests ran.
type thermalSummary struct {
	// throttled is true if any check found the CPU thermally throttling
	// (the thermal or PROCHOT throttle flag active), or the machine's record
	// of throttling (MSR log bits, kernel throttle counters) changed since
	// the tests started.
	throttled  bool
	maxCelsius float64 // hottest reading of any sensor; 0 if none
}

// warning describes thermal throttling for the final Report, or is "" if
// there was none.
func (s thermalSummary) warning(t profile.Thermal) string {
	if !s.throttled {
		return ""
	}
	return fmt.Sprintf("thermal throttling during verification (hottest sensor %.1f °C, below the critical temperature %.1f °C)", s.maxCelsius, t.CriticalCelsius)
}

// watchThermal checks the machine's temperatures and throttle flags now and
// every poll interval until the returned stop function is called, which
// checks the record of throttling once more and returns what it saw. When a
// sensor reaches the critical temperature it calls onCritical once and stops
// checking.
func watchThermal(ctx context.Context, root sysroot.Root, t profile.Thermal, onCritical func(criticalTemperature)) (stop func() thermalSummary) {
	ctx, cancel := context.WithCancel(ctx)
	done := make(chan struct{})
	var summary thermalSummary
	startRecord := telemetry.ReadThrottleRecord(root)
	checkRecord := func() {
		if telemetry.ReadThrottleRecord(root).Since(startRecord) {
			summary.throttled = true
		}
	}
	check := func() bool {
		tel := telemetry.Read(root)
		if tel.Throttle.Thermal == report.FlagActive || tel.Throttle.PROCHOT == report.FlagActive {
			summary.throttled = true
		}
		checkRecord()
		for _, s := range tel.Temperatures {
			summary.maxCelsius = max(summary.maxCelsius, s.Celsius)
			if s.Celsius >= t.CriticalCelsius {
				onCritical(criticalTemperature{sensor: s, critical: t.CriticalCelsius})
				return false
			}
		}
		return true
	}
	go func() {
		defer close(done)
		if !check() {
			return
		}
		tick := time.NewTicker(t.PollInterval.Duration)
		defer tick.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-tick.C:
				if !check() {
					return
				}
			}
		}
	}()
	return func() thermalSummary { cancel(); <-done; checkRecord(); return summary }
}
