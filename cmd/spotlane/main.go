package main

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"strings"

	"gopkg.in/yaml.v3"

	"github.com/spotlane/spotlane/pkg/agent/nodeshim"
	"github.com/spotlane/spotlane/pkg/config"
)

var version = "dev"

const usage = `spotlane — multi-cloud ephemeral CI runners

Usage:
  spotlane agent                       (runs on runner VMs)
  spotlane import runs-on <file>       convert a RunsOn runs-on.yml to spotlane.yml
  spotlane validate <spotlane.yml>
  spotlane github-app manifest -url <https://...> [-org acme]   print the GitHub App manifest
  spotlane github-app create   -url <https://...> [-org acme]   create the app via browser, save credentials
  spotlane version
`

func main() {
	if node, ok := nodeshim.Invoked(os.Args[0]); ok {
		os.Exit(nodeshim.Main(node, os.Args, os.Environ()))
	}
	if len(os.Args) < 2 {
		fmt.Fprint(os.Stderr, usage)
		os.Exit(2)
	}
	var err error
	switch os.Args[1] {
	case "agent":
		os.Exit(runAgent(os.Args[2:]))
	case "import":
		err = runImport(os.Args[2:])
	case "github-app":
		err = runGitHubApp(os.Args[2:])
	case "validate":
		err = runValidate(os.Args[2:])
	case "version":
		fmt.Println(version)
	default:
		fmt.Fprint(os.Stderr, usage)
		os.Exit(2)
	}
	if err != nil {
		fmt.Fprintln(os.Stderr, "error:", err)
		os.Exit(1)
	}
}

func runImport(args []string) error {
	if len(args) != 2 || args[0] != "runs-on" {
		return errors.New("usage: spotlane import runs-on <file>")
	}
	f, err := os.Open(args[1])
	if err != nil {
		return err
	}
	defer func() { _ = f.Close() }()
	cfg, warns, err := config.ImportRunsOn(f)
	for _, w := range warns {
		fmt.Fprintln(os.Stderr, "warning:", w)
	}
	if err != nil {
		return err
	}
	enc := yaml.NewEncoder(os.Stdout)
	enc.SetIndent(2)
	return enc.Encode(cfg)
}

func runValidate(args []string) error {
	if len(args) != 1 {
		return errors.New("usage: spotlane validate <spotlane.yml>")
	}
	f, err := os.Open(args[0])
	if err != nil {
		return err
	}
	defer func() { _ = f.Close() }()
	cfg, err := config.Load(f)
	if err != nil {
		return err
	}
	problems, warnings := cfg.Lint()
	for _, w := range warnings {
		fmt.Fprintln(os.Stderr, "warning:", w)
	}
	if len(problems) > 0 {
		return fmt.Errorf("config: %s", strings.Join(problems, "; "))
	}
	return json.NewEncoder(os.Stdout).Encode(map[string]any{"ok": true, "runners": len(cfg.Runners)})
}
