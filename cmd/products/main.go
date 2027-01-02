package main

import (
	"context"
	"os"
	"os/signal"
	"syscall"

	"github.com/spf13/cobra"
	"go.uber.org/zap"
)

// version is set at build time via -ldflags "-X main.version=...".
var version = "dev"

func main() {
	logger, _ := zap.NewProduction()
	zap.ReplaceGlobals(logger)

	var configPath string
	cmd := &cobra.Command{
		Use:   "homebox-products",
		Short: "Product search by barcode, name and brand",
		RunE: func(cmd *cobra.Command, _ []string) error {
			cfg, err := loadConfig(configPath)
			if err != nil {
				return err
			}

			ctx, stop := signal.NotifyContext(cmd.Context(), os.Interrupt, syscall.SIGTERM)
			defer stop()

			return run(ctx, cfg, version, logger)
		},
	}
	cmd.PersistentFlags().StringVar(&configPath, "config", "", "config file path")

	if err := cmd.ExecuteContext(context.Background()); err != nil {
		logger.Fatal("Unable to run", zap.Error(err))
	}
}
