package plugins

import (
	"context"
	"fmt"
	"math"
	"strings"

	"github.com/gdubicki/dynamotd/dynamotd"
	"github.com/shirou/gopsutil/v4/sensors"
)

const (
	temperatureLabel    = "Temperature"
	defaultTempWarning  = 80.0
	defaultTempCritical = 90.0
	maxValidTempC       = 150.0
)

type temperatureSettings struct {
	dynamotd.Thresholds `yaml:",inline"`
	Always              bool `yaml:"always"`
}

func (settings temperatureSettings) Validate() error {
	return settings.Thresholds.Validate()
}

func init() {
	dynamotd.Register(temperatureLabel, temperatureSettings{
		Thresholds: dynamotd.Thresholds{Warning: defaultTempWarning, Critical: defaultTempCritical},
	}, Temperature, "temperature")
}

// for mocking in tests
var getTemperatures = sensors.TemperaturesWithContext

// Temperature shows the hottest CPU and disk sensors that have reached their
// temperature threshold, or all of them when always is true.
func Temperature(ctx context.Context, settings temperatureSettings) []dynamotd.Row {
	readings, err := getTemperatures(ctx)
	if err != nil || len(readings) == 0 {
		return nil
	}

	hottest := map[string]sensors.TemperatureStat{}
	for _, reading := range readings {
		if math.IsNaN(reading.Temperature) || reading.Temperature <= 0 || reading.Temperature > maxValidTempC {
			continue
		}
		name := temperatureSensorName(reading.SensorKey)
		if name == "" {
			continue
		}
		if prev, ok := hottest[name]; !ok || reading.Temperature > prev.Temperature {
			hottest[name] = reading
		}
	}

	var values []dynamotd.ColorString
	for _, name := range []string{"CPU", "Disk"} {
		reading, ok := hottest[name]
		if !ok {
			continue
		}
		thresholds := resolveTempThresholds(reading, settings.Thresholds)
		if !settings.Always && reading.Temperature < thresholds.Warning {
			continue
		}
		if len(values) > 0 {
			values = append(values, dynamotd.ValueDescription(", "))
		}
		values = append(values, dynamotd.ColorString{
			Color: thresholds.Color(reading.Temperature),
			Text:  fmt.Sprintf("%s %.0f°C", name, reading.Temperature),
		})
	}

	if len(values) == 0 {
		return nil
	}
	return []dynamotd.Row{{
		Label: dynamotd.SingleColorLabel(temperatureLabel),
		Value: dynamotd.ToColorText(values...),
	}}
}

func resolveTempThresholds(reading sensors.TemperatureStat, configured dynamotd.Thresholds) dynamotd.Thresholds {
	if configured.Warning != defaultTempWarning || configured.Critical != defaultTempCritical {
		return configured
	}
	thresholds := configured
	if reading.High > 0 {
		thresholds.Warning = reading.High * 0.9
		thresholds.Critical = reading.High
	}
	if reading.Critical > 0 {
		thresholds.Critical = reading.Critical
	}
	if thresholds.Warning > thresholds.Critical {
		thresholds.Warning = thresholds.Critical * 0.9
	}
	return thresholds
}

func temperatureSensorName(key string) string {
	lower := strings.ToLower(strings.TrimSpace(key))
	switch {
	case strings.Contains(lower, "cpu"), strings.Contains(lower, "coretemp"), strings.Contains(lower, "package"):
		return "CPU"
	case strings.Contains(lower, "nvme"), strings.Contains(lower, "disk"), strings.Contains(lower, "drive"):
		return "Disk"
	default:
		return ""
	}
}
