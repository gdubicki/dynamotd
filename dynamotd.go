package main

import (
	"flag"
	"fmt"
	"os"
	"strings"

	"github.com/fatih/color"
	"github.com/gdubicki/dynamotd/dynamotd"
	"github.com/gdubicki/dynamotd/plugins"
)

// set during the build
var version = "dev"

func main() {
	var flagForceColor = flag.Bool("force-color", false, "Force color output")
	var flagNoColor = flag.Bool("no-color", false, "Disable color output")
	var flagVersion = flag.Bool("version", false, "Print version and exit")
	var flagCheck = flag.Bool("check", false, "Check the config file and exit")
	var flagConfig = flag.String("config", "", "Path to the config file (default: first of "+strings.Join(configPaths(), ", ")+")")

	flag.Usage = func() {
		_, _ = fmt.Fprint(flag.CommandLine.Output(), `Usage:
  dynamotd [options]              Show the MOTD
  dynamotd install [options]      Show the MOTD on every login, see "dynamotd install -help"
  dynamotd uninstall [options]    Stop showing it, see "dynamotd uninstall -help"

Options:
`)
		flag.PrintDefaults()
	}

	flag.Parse()

	if *flagVersion {
		fmt.Println(version)
		return
	}

	switch command := flag.Arg(0); command {
	case "":
	case "install", "uninstall":
		exitOnError(runInstallCommand(command, flag.Args()[1:]))
		return
	case plugins.RefreshUpdatesCommand:
		os.Exit(plugins.RefreshUpdates())
	default:
		exitOnError(fmt.Errorf("unknown command: %s, see: dynamotd -help", command))
	}

	if *flagNoColor {
		color.NoColor = true
	} else if *flagForceColor {
		color.NoColor = false
	}

	exitOnError(run(*flagConfig, *flagCheck))
}

func exitOnError(err error) {
	if err != nil {
		fmt.Fprintf(os.Stderr, "dynamotd: %s\n", err)
		os.Exit(1)
	}
}

func run(configPath string, checkOnly bool) error {
	cfg, rowTypes, err := loadRowTypes(configPath)
	if checkOnly {
		if err != nil {
			return err
		}
		if cfg.Path == "" {
			fmt.Println("No config file found, the defaults are OK.")
		} else {
			fmt.Printf("Config file %s is OK.\n", cfg.Path)
		}
		return nil
	}

	// a mistake in the config shouldn't leave the user without the MOTD
	var configIssue []dynamotd.Row
	if err != nil {
		configIssue = []dynamotd.Row{configIssueRow(err), {}}
		cfg = fallbackConfig()
		if rowTypes, err = dynamotd.Lookup(cfg.Rows); err != nil {
			return err
		}
	}

	if err := dynamotd.SetDateFormat(cfg.DateFormat); err != nil {
		return err
	}
	dynamotd.Print(append(configIssue, dynamotd.Generate(rowTypes, cfg.Timeout)...))
	return nil
}

func loadRowTypes(configPath string) (config, []dynamotd.RowType, error) {
	cfg, err := loadConfig(configPath)
	if err != nil {
		return config{}, nil, err
	}
	rowTypes, err := dynamotd.Lookup(cfg.Rows)
	if err != nil {
		return config{}, nil, fmt.Errorf("error in config file %s: %w", cfg.Path, err)
	}
	return cfg, rowTypes, nil
}

func configIssueRow(err error) dynamotd.Row {
	// the YAML errors have multiple lines
	message := strings.Join(strings.Fields(err.Error()), " ")
	return dynamotd.Row{
		Label: dynamotd.SingleColorLabel("Config"),
		Value: dynamotd.ToColorText(
			dynamotd.ValueCritical(message),
			dynamotd.ValueDescription(" - using the defaults, without network requests"),
		),
	}
}
