package easybackups

import (
	"context"

	laravel "go.laravel.com"
	"go.laravel.com/schedule"
)

type EasyBackups struct {
	configure []func(cfg *Config)
	config    Config
	schedule  *schedule.Schedule
}

func New(configure ...func(cfg *Config)) *EasyBackups {
	return &EasyBackups{configure: configure}
}

func (e *EasyBackups) Register(app *laravel.Registrar) error {
	cfg := configFromEnv(app.Env())
	for _, change := range e.configure {
		change(&cfg)
	}
	if err := cfg.validate(); err != nil {
		return err
	}
	e.config = cfg

	app.Services(e)
	app.Views(viewNamespace, views())
	app.Jobs(BackupJob{}, RestoreJob{})
	app.Commands(wizardCommand{}, &createCommand{}, &restoreCommand{}, &listCommand{}, manageCommand{}, &statusCommand{})
	app.Schedule(func(_ context.Context, s *schedule.Schedule) { e.schedule = s })

	return nil
}

func From(ctx context.Context) *EasyBackups {
	return laravel.ServicesOf[*EasyBackups](ctx)
}

func (e *EasyBackups) Config() Config {
	return e.config
}
