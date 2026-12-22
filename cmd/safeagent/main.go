package main

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"log/slog"
	"os"
	"os/signal"
	"syscall"
	"time"

	"github.com/yv1ing/SafeAgent/internal/app"
	"github.com/yv1ing/SafeAgent/internal/evidence"
	"github.com/yv1ing/SafeAgent/internal/ledger"
	"github.com/yv1ing/SafeAgent/internal/platform/config"
	"github.com/yv1ing/SafeAgent/internal/platform/signing"
	"github.com/yv1ing/SafeAgent/internal/storage/entity"
	"github.com/yv1ing/SafeAgent/internal/storage/repository"
	"github.com/yv1ing/SafeAgent/internal/transport/console"
	"github.com/yv1ing/SafeAgent/web"
)

var (
	version   = "dev"
	commit    = "unknown"
	buildTime = "unknown"
)

func main() {
	slog.SetDefault(slog.New(slog.NewJSONHandler(os.Stderr, nil)))
	if err := run(); err != nil {
		slog.Error("SafeAgent stopped", "reason", err.Error())
		os.Exit(1)
	}
}

func run() error {
	configurationPath := flag.String("config", "config.toml", "configuration file")
	output := flag.String("output", "", "generated artifact path")
	flag.Parse()
	command := "serve"
	if flag.NArg() > 0 {
		command = flag.Arg(0)
	}
	// Commands that do not serve traffic do not need a configuration. keygen runs on a fresh host
	// before any configuration exists, which is exactly when an operator needs the signing pair.
	configuration, err := config.Load(*configurationPath)
	if err != nil && command != "openapi" && command != "schema" && command != "version" && command != "keygen" && command != "verify-bundle" {
		return err
	}
	ctx, cancel := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer cancel()
	switch command {
	case "version":
		fmt.Printf("safeagent version=%s commit=%s build_time=%s\n", version, commit, buildTime)
		return nil
	case "openapi":
		payload, err := console.Specification()
		if err != nil {
			return err
		}
		return write(*output, payload)
	case "schema":
		baseline, err := repository.Baseline()
		if err != nil {
			return err
		}
		return write(*output, []byte(baseline))
	case "keygen":
		return keygen(flag.Args()[1:])
	case "serve":
		key, err := configuration.Key()
		if err != nil {
			return err
		}
		signer, err := configuration.Signer()
		if err != nil {
			return err
		}
		database := repository.Open(configuration.DatabaseURL, key, signer)
		defer database.Close()
		frontend, err := web.Assets()
		if err != nil {
			return err
		}
		return app.Run(ctx, configuration, database, frontend)
	case "verify-task":
		database, err := openStore(configuration)
		if err != nil {
			return err
		}
		defer database.Close()
		return verifyTask(ctx, database, flag.Args()[1:])
	case "export-bundle":
		database, err := openStore(configuration)
		if err != nil {
			return err
		}
		defer database.Close()
		return exportBundle(ctx, database, flag.Args()[1:])
	case "verify-bundle":
		return verifyBundle(flag.Args()[1:])
	default:
		return fmt.Errorf("unknown command %q", command)
	}
}

// openStore opens the database for a command that reads or writes the ledger. The encryption key and
// the signing key are both needed: one decrypts stored content, the other verifies checkpoint chains.
func openStore(configuration config.Config) (*repository.Store, error) {
	key, err := configuration.Key()
	if err != nil {
		return nil, err
	}
	signer, err := configuration.Signer()
	if err != nil {
		return nil, err
	}
	return repository.Open(configuration.DatabaseURL, key, signer), nil
}

func keygen(args []string) error {
	flags := flag.NewFlagSet("keygen", flag.ContinueOnError)
	privatePath := flags.String("private", "signing.pem", "private key output path")
	publicPath := flags.String("public", "signing.pub", "public key output path")
	if err := flags.Parse(args); err != nil {
		return err
	}
	private, public, err := signing.Generate()
	if err != nil {
		return err
	}
	if err := writeMode(*privatePath, private, 0o600); err != nil {
		return err
	}
	return write(*publicPath, public)
}

func verifyTask(ctx context.Context, database *repository.Store, args []string) error {
	flags := flag.NewFlagSet("verify-task", flag.ContinueOnError)
	projectID := flags.String("project", "", "verify one project")
	taskID := flags.String("task", "", "verify one task id")
	limit := flags.Int("limit", 0, "maximum tasks to verify; 0 verifies every task")
	jsonOutput := flags.Bool("json", false, "print a JSON report")
	if err := flags.Parse(args); err != nil {
		return err
	}
	if *limit < 0 {
		return fmt.Errorf("-limit must be zero or positive")
	}
	if err := database.VerifySchema(ctx); err != nil {
		return err
	}
	reports, err := database.VerifyTasks(ctx, *projectID, *taskID, *limit)
	if err != nil {
		return err
	}
	if *jsonOutput {
		payload, err := json.MarshalIndent(reports, "", "  ")
		if err != nil {
			return err
		}
		fmt.Println(string(payload))
	} else {
		for _, report := range reports {
			line := fmt.Sprintf("task %s: %s events=%d head=%s", report.TaskID, report.Report.Status, report.Report.Events, report.Report.Head)
			if report.Report.Error != "" {
				line += " error=" + report.Report.Error
			}
			fmt.Println(line)
		}
	}
	for _, report := range reports {
		if report.Report.Status != ledger.StatusVerified && report.Report.Status != ledger.StatusInProgress {
			return fmt.Errorf("task verification failed for %s", report.TaskID)
		}
	}
	return nil
}

func exportBundle(ctx context.Context, database *repository.Store, args []string) error {
	flags := flag.NewFlagSet("export-bundle", flag.ContinueOnError)
	projectID := flags.String("project", "", "project id")
	taskID := flags.String("task", "", "task id")
	output := flags.String("output", "", "output file (required)")
	if err := flags.Parse(args); err != nil {
		return err
	}
	if *projectID == "" || *taskID == "" {
		return fmt.Errorf("-project and -task are required")
	}
	if *output == "" {
		return fmt.Errorf("-output is required because the bundle contains decrypted content")
	}
	if err := database.VerifySchema(ctx); err != nil {
		return err
	}
	bundle, err := database.EvidenceBundle(ctx, *projectID, *taskID)
	if err != nil {
		return err
	}
	detail, _ := json.Marshal(map[string]string{"task_id": *taskID})
	if err := database.RecordOperation(ctx, &entity.OperationLog{
		ID: ledger.NewID("op"), Action: "cli.export_bundle", ProjectID: *projectID,
		Detail: detail, CreatedAt: time.Now().UTC(),
	}); err != nil {
		return err
	}
	payload, err := evidence.Marshal(bundle)
	if err != nil {
		return err
	}
	return writePrivate(*output, payload)
}

// verifyBundle checks an exported bundle offline: it needs the file and, optionally, a pinned public
// key. Without a pin it trusts the key the bundle carries, which proves internal consistency but not
// which process produced it.
func verifyBundle(args []string) error {
	flags := flag.NewFlagSet("verify-bundle", flag.ContinueOnError)
	path := flags.String("file", "", "bundle file")
	pinned := flags.String("public-key", "", "pinned public key file; defaults to the key inside the bundle")
	if err := flags.Parse(args); err != nil {
		return err
	}
	if *path == "" {
		return fmt.Errorf("-file is required")
	}
	payload, err := os.ReadFile(*path)
	if err != nil {
		return err
	}
	bundle, err := evidence.Unmarshal(payload)
	if err != nil {
		return err
	}
	public, err := evidence.PublicKeyOf(bundle)
	if err != nil {
		return err
	}
	if *pinned != "" {
		value, err := os.ReadFile(*pinned)
		if err != nil {
			return err
		}
		public, err = signing.ParsePublicKey(value)
		if err != nil {
			return err
		}
	}
	report := evidence.Verify(bundle, public)
	encoded, _ := json.MarshalIndent(report, "", "  ")
	fmt.Println(string(encoded))
	if !report.Valid {
		return errors.New("bundle verification failed")
	}
	return nil
}

func write(path string, payload []byte) error {
	return writeMode(path, payload, 0o644)
}

// writePrivate protects a bundle: it carries decrypted segment content, so a group- or
// world-readable file would leak what the database keeps encrypted.
func writePrivate(path string, payload []byte) error {
	if path == "" {
		return errors.New("an output path is required")
	}
	return writeMode(path, payload, 0o600)
}

func writeMode(path string, payload []byte, mode os.FileMode) error {
	if path == "" {
		_, err := os.Stdout.Write(payload)
		return err
	}
	file, err := os.OpenFile(path, os.O_CREATE|os.O_TRUNC|os.O_WRONLY, mode)
	if err != nil {
		return err
	}
	// WriteFile only applies the mode when it creates the file; an existing export must be
	// tightened too, because a bundle carries decrypted segment content.
	if err := file.Chmod(mode); err != nil {
		_ = file.Close()
		return err
	}
	if _, err := file.Write(payload); err != nil {
		_ = file.Close()
		return err
	}
	return file.Close()
}
