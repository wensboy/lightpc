package cmd

import (
	"context"
	"fmt"
	"os"

	"github.com/urfave/cli/v3"
	"github.com/wensboy/lightpc/backend/bootstrap"
	domainConfig "github.com/wensboy/lightpc/backend/domain/config"
	domainContext "github.com/wensboy/lightpc/backend/domain/context"
	"github.com/wensboy/lightpc/backend/internal/cast"
)

// Execute runs the program with the given embedded context and answers the exit code.
func Execute(eCtx domainContext.EmbedContext) int {
	cfg := bootstrap.SetupConfig(eCtx)
	flagSource := cfg.Sources(domainConfig.SourceFlag)[0]
	v, ok := flagSource.Lookup("lightpc")
	if !ok {
		fmt.Fprintln(os.Stderr, "lightpc cannot be started through the cli interface")
		return 1
	}
	rootCmd, ok := cast.To[*cli.Command](v)
	if !ok {
		fmt.Fprintln(os.Stderr, "the root command could not be resolved")
		return 1
	}
	appCtx := domainContext.AppContext{
		Context:       context.Background(),
		EmbedContext:  eCtx,
		ConfigContext: cfg,
		ErrorContext:  bootstrap.SetupErrors(cfg),
	}
	setupCommand(rootCmd, appCtx)
	if err := rootCmd.Run(appCtx, os.Args); err != nil {
		fmt.Fprintln(os.Stderr, err.Error())
		return 1
	}
	return 0
}
