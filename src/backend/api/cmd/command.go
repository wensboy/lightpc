package cmd

import (
	"context"

	"github.com/urfave/cli/v3"
	"github.com/wensboy/lightpc/backend/bootstrap"
	domainContext "github.com/wensboy/lightpc/backend/domain/context"
)

func setupCommand(root *cli.Command, appCtx domainContext.AppContext) {
	// lightpc
	root.Action = func(ctx context.Context, c *cli.Command) error {
		return bootstrap.Boot(domainContext.BootContext{
			Mode:       uint8(c.Int("mode")),
			AppContext: appCtx,
		})
	}
}
