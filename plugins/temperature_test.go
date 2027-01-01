package plugins

import (
	"context"
	"errors"
	"math"
	"testing"

	"github.com/gdubicki/dynamotd/dynamotd"
	"github.com/shirou/gopsutil/v4/sensors"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func mockTemperatures(readings ...sensors.TemperatureStat) func() {
	original := getTemperatures
	getTemperatures = func(context.Context) ([]sensors.TemperatureStat, error) { return readings, nil }
	return func() { getTemperatures = original }
}

func defaultTemperatureSettings() temperatureSettings {
	return temperatureSettings{
		Thresholds: dynamotd.Thresholds{Warning: defaultTempWarning, Critical: defaultTempCritical},
	}
}

func TestTemperatureOnlyShowsHotSensors(t *testing.T) {
	cleanup := mockTemperatures(
		sensors.TemperatureStat{SensorKey: "coretemp_core_0", Temperature: 70},
		sensors.TemperatureStat{SensorKey: "nvme_composite", Temperature: 94},
	)
	t.Cleanup(cleanup)

	rows := Temperature(context.Background(), defaultTemperatureSettings())

	require.Len(t, rows, 1)
	assert.Equal(t, "Temperature", rows[0].Label.String())
	assert.Equal(t, "Disk 94°C", rows[0].Value.String())
	assert.Equal(t, []string{"Disk 94°C"}, colored(rows[0], dynamotd.ValueCriticalColor))
}

func TestTemperatureAlwaysShowsSensors(t *testing.T) {
	cleanup := mockTemperatures(sensors.TemperatureStat{SensorKey: "coretemp_core_0", Temperature: 45})
	t.Cleanup(cleanup)

	settings := defaultTemperatureSettings()
	settings.Always = true
	rows := Temperature(context.Background(), settings)

	require.Len(t, rows, 1)
	assert.Equal(t, "CPU 45°C", rows[0].Value.String())
	assert.Empty(t, colored(rows[0], dynamotd.ValueWarningColor))
	assert.Empty(t, colored(rows[0], dynamotd.ValueCriticalColor))
}

func TestTemperatureUsesManufacturerLimit(t *testing.T) {
	cleanup := mockTemperatures(sensors.TemperatureStat{SensorKey: "coretemp_core_0", Temperature: 76, High: 80, Critical: 95})
	t.Cleanup(cleanup)

	rows := Temperature(context.Background(), defaultTemperatureSettings())

	require.Len(t, rows, 1)
	assert.Equal(t, []string{"CPU 76°C"}, colored(rows[0], dynamotd.ValueWarningColor))
}

func TestTemperatureKeepsCustomThresholdsOverManufacturerLimit(t *testing.T) {
	cleanup := mockTemperatures(sensors.TemperatureStat{SensorKey: "coretemp_core_0", Temperature: 76, High: 80, Critical: 95})
	t.Cleanup(cleanup)

	settings := temperatureSettings{
		Thresholds: dynamotd.Thresholds{Warning: 85, Critical: 95},
	}
	assert.Empty(t, Temperature(context.Background(), settings))
}

func TestTemperatureHandlesInvertedManufacturerLimits(t *testing.T) {
	cleanup := mockTemperatures(sensors.TemperatureStat{SensorKey: "coretemp_core_0", Temperature: 66, High: 95, Critical: 70})
	t.Cleanup(cleanup)

	rows := Temperature(context.Background(), defaultTemperatureSettings())

	require.Len(t, rows, 1)
	assert.Equal(t, []string{"CPU 66°C"}, colored(rows[0], dynamotd.ValueWarningColor))
}

func TestTemperatureDeduplicatesToHottestPerGroup(t *testing.T) {
	cleanup := mockTemperatures(
		sensors.TemperatureStat{SensorKey: "coretemp_core_0", Temperature: 82},
		sensors.TemperatureStat{SensorKey: "coretemp_core_1", Temperature: 93},
		sensors.TemperatureStat{SensorKey: "coretemp_package_id_0", Temperature: 88},
		sensors.TemperatureStat{SensorKey: "nvme_composite_0", Temperature: 81},
		sensors.TemperatureStat{SensorKey: "nvme_sensor_1", Temperature: 86},
	)
	t.Cleanup(cleanup)

	rows := Temperature(context.Background(), defaultTemperatureSettings())

	require.Len(t, rows, 1)
	assert.Equal(t, "CPU 93°C, Disk 86°C", rows[0].Value.String())
	assert.Equal(t, []string{"CPU 93°C"}, colored(rows[0], dynamotd.ValueCriticalColor))
	assert.Equal(t, []string{"Disk 86°C"}, colored(rows[0], dynamotd.ValueWarningColor))
}

func TestTemperatureIgnoresUnrelatedAndBogusSensors(t *testing.T) {
	cleanup := mockTemperatures(
		sensors.TemperatureStat{SensorKey: "acpitz", Temperature: 99},
		sensors.TemperatureStat{SensorKey: "pch_cannonlake", Temperature: 95},
		sensors.TemperatureStat{SensorKey: "", Temperature: 95},
		sensors.TemperatureStat{SensorKey: "coretemp_core_0", Temperature: 0},
		sensors.TemperatureStat{SensorKey: "coretemp_core_1", Temperature: -12},
		sensors.TemperatureStat{SensorKey: "coretemp_core_2", Temperature: 200},
		sensors.TemperatureStat{SensorKey: "coretemp_core_3", Temperature: math.NaN()},
	)
	t.Cleanup(cleanup)

	settings := defaultTemperatureSettings()
	settings.Always = true
	assert.Empty(t, Temperature(context.Background(), settings))
}

func TestTemperatureErrorIsNotShown(t *testing.T) {
	original := getTemperatures
	getTemperatures = func(context.Context) ([]sensors.TemperatureStat, error) {
		return nil, errors.New("no sensors")
	}
	t.Cleanup(func() { getTemperatures = original })

	assert.Empty(t, Temperature(context.Background(), defaultTemperatureSettings()))
}

func TestTemperatureWithoutSensorsIsNotShown(t *testing.T) {
	cleanup := mockTemperatures()
	t.Cleanup(cleanup)
	assert.Empty(t, Temperature(context.Background(), defaultTemperatureSettings()))
}
