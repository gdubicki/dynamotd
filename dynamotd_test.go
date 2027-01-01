package main

import (
	"io"
	"os"
	"path/filepath"
	"testing"

	"github.com/fatih/color"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func runWithConfig(t *testing.T, config string, checkOnly bool) (string, error) {
	path := filepath.Join(t.TempDir(), "test.yaml")
	require.NoError(t, os.WriteFile(path, []byte(config), 0o600))

	stdout, noColor := os.Stdout, color.NoColor
	defer func() { os.Stdout, color.NoColor = stdout, noColor }()
	color.NoColor = true
	output, err := os.Create(filepath.Join(t.TempDir(), "output"))
	require.NoError(t, err)
	defer func() { _ = output.Close() }()
	os.Stdout = output

	runErr := run(path, checkOnly)

	_, err = output.Seek(0, io.SeekStart)
	require.NoError(t, err)
	content, err := io.ReadAll(output)
	require.NoError(t, err)
	return string(content), runErr
}

func TestConfigIssueIsShownWithTheMOTD(t *testing.T) {
	// neither the network requests nor the slow rows are needed for this test
	origRows := defaultRows
	t.Cleanup(func() { defaultRows = origRows })
	defaultRows = rowConfigs("timestamp")

	for config, expected := range map[string]string{
		"rows: [timestamp, lod]":                                   "lod",
		"rows:\n  - memory:\n      warning: 99\n      critical: 1": "warning threshold",
		"row: []\ntimeot: 1s":                                      "field timeot not found",
		"rows: [":                                                  "yaml: line 1",
	} {
		output, err := runWithConfig(t, config, false)
		require.NoError(t, err)
		assert.Regexp(t, `^Config +: error in config file .*/test.yaml: .*`+expected+`.* - using the defaults, without network requests\n\nInformation as of : `, output)

		// -check only reports it
		output, err = runWithConfig(t, config, true)
		assert.ErrorContains(t, err, expected)
		assert.Empty(t, output)
	}
}

func TestNoConfigIssue(t *testing.T) {
	output, err := runWithConfig(t, "rows: [timestamp]", false)
	require.NoError(t, err)
	assert.Regexp(t, `^Information as of : .*\n$`, output)
}

func TestFallbackConfigMakesNoNetworkRequests(t *testing.T) {
	cfg := fallbackConfig()

	// all the other rows get their data locally
	require.Len(t, cfg.Rows, len(defaultRows)-1)
	for _, row := range cfg.Rows {
		assert.NotEqual(t, "distro", row.Name)
		if row.Name == "ip" {
			var settings map[string]bool
			require.NoError(t, row.Settings.Decode(&settings))
			assert.Equal(t, map[string]bool{"external": false}, settings)
		}
	}
	for _, row := range defaultRows {
		assert.Nil(t, row.Settings, "the defaults must not be changed")
	}
}
