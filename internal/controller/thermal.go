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

// watchThermal checks the machine's temperatures now and every poll interval
// until the returned stop function is called. When a sensor reaches the
// critical temperature it calls onCritical once and stops checking.
func watchThermal(ctx context.Context, root sysroot.Root, t profile.Thermal, onCritical func(criticalTemperature)) (stop func()) {
	ctx, cancel := context.WithCancel(ctx)
	done := make(chan struct{})
	check := func() bool {
		for _, s := range telemetry.Read(root).Temperatures {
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
	return func() { cancel(); <-done }
}
