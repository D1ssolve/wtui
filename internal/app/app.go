package app

import (
	"context"
	"fmt"
	"log/slog"
	"os/exec"

	"github.com/D1ssolve/wtui/internal/ai"
	"github.com/D1ssolve/wtui/internal/config"
	"github.com/D1ssolve/wtui/internal/discovery"
	"github.com/D1ssolve/wtui/internal/dotnet"
	"github.com/D1ssolve/wtui/internal/forge"
	"github.com/D1ssolve/wtui/internal/git"
	"github.com/D1ssolve/wtui/internal/gitflow"
	"github.com/D1ssolve/wtui/internal/launcher"
	"github.com/D1ssolve/wtui/internal/logutil"
	"github.com/D1ssolve/wtui/internal/sln"
	"github.com/D1ssolve/wtui/internal/task"
	"github.com/D1ssolve/wtui/internal/validation"
)

type Dependencies struct {
	Manager           task.Manager
	MetadataGenerator task.MetadataGenerator
	Assistant         ai.Assistant
	ResolvedFlow      *gitflow.ResolvedGitFlow
	Launchers         *launcher.Service
	LazygitAvailable  bool
	GlabAvailable     bool
	GhAvailable       bool
}

func BuildDependencies(cfg *config.Config, logger *slog.Logger) (Dependencies, error) {
	provider, err := buildAIProvider(cfg.AI)
	if err != nil {
		return Dependencies{}, fmt.Errorf("configure AI generation: %w", err)
	}
	resolvedFlow, err := gitflow.Resolve(cfg)
	if err != nil {
		return Dependencies{}, fmt.Errorf("configure workflow: %w", err)
	}

	forgeCtx := context.Background()
	glabAvailable := forge.IsGlabAvailable(forgeCtx)
	ghAvailable := forge.IsGhAvailable(forgeCtx)
	forgeClients := buildForgeClients(cfg, glabAvailable, ghAvailable)
	_, lazygitErr := exec.LookPath("lazygit")

	gitClient := git.NewRemoteCommandClient(logger, cfg.ServiceRemote())
	manager := buildManager(cfg, logger, resolvedFlow, forgeClients, gitClient)
	launchers := launcher.Options{
		Env:      launcher.SystemEnv(),
		StateDir: logutil.XDGStateDir("wtui"),
		Editor:   cfg.ConfiguredEditor(),
	}
	if cfg.Open != nil {
		// Only the configured tools: the service lists every extra entry as installed.
		launchers.Extra, launchers.Pins = cfg.Open.Launchers(nil)
	}
	return Dependencies{
		Manager:           manager,
		MetadataGenerator: task.NewMetadataGenerator(manager, gitClient, provider, resolvedFlow),
		Assistant:         provider,
		ResolvedFlow:      resolvedFlow,
		Launchers:         launcher.NewService(launchers),
		LazygitAvailable:  lazygitErr == nil,
		GlabAvailable:     glabAvailable,
		GhAvailable:       ghAvailable,
	}, nil
}

func buildManager(
	cfg *config.Config,
	logger *slog.Logger,
	resolvedFlow *gitflow.ResolvedGitFlow,
	forgeClients map[forge.ForgeProvider]forge.ForgeClient,
	gitClient git.Client,
) task.Manager {
	disc := discovery.NewCached(discovery.New(cfg, gitClient, logger))
	dotnetClient := dotnet.NewCommandClient(logger)
	slnMgr := sln.NewManager(dotnetClient, logger)
	validator := validation.NewTaskValidator(gitClient)

	return task.New(cfg, gitClient, disc, slnMgr, validator, resolvedFlow, forgeClients, logger)
}

func buildForgeClients(cfg *config.Config, glabAvailable bool, ghAvailable bool) map[forge.ForgeProvider]forge.ForgeClient {
	forgeClients := make(map[forge.ForgeProvider]forge.ForgeClient)
	if glabAvailable {
		forgeClients[forge.ForgeProviderGitLab] = forge.NewGlabClient(cfg.RootDir)
	}
	if ghAvailable {
		forgeClients[forge.ForgeProviderGitHub] = forge.NewGhClient(cfg.RootDir)
	}
	return forgeClients
}
