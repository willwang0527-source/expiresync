package scheduler

import (
	"context"
	"log/slog"

	"github.com/robfig/cron/v3"
)

// JobFunc is the function signature for a scheduled backup job.
type JobFunc func(ctx context.Context)

// Scheduler wraps robfig/cron and manages the lifecycle of the backup job.
type Scheduler struct {
	cron   *cron.Cron
	logger *slog.Logger
}

// New creates a new Scheduler. The cron instance uses the standard 5-field
// expression format (minute hour dom month dow) plus the robfig extensions
// such as "@every 1h" and "@daily". 6-field expressions (with seconds) are
// also supported.
func New(logger *slog.Logger) *Scheduler {
	c := cron.New(
		cron.WithParser(cron.NewParser(
			cron.SecondOptional|cron.Minute|cron.Hour|cron.Dom|cron.Month|cron.Dow|cron.Descriptor,
		)),
		cron.WithLogger(cron.VerbosePrintfLogger(&cronLogger{logger: logger})),
	)
	return &Scheduler{cron: c, logger: logger}
}

// Add registers a job with the given schedule expression. The job receives the
// provided context so it can respect cancellation.
// schedule accepts standard cron expressions (with or without seconds field)
// and robfig shorthands: @yearly, @monthly, @weekly, @daily, @hourly,
// @every <duration>.
func (s *Scheduler) Add(schedule string, ctx context.Context, job JobFunc) error {
	_, err := s.cron.AddFunc(schedule, func() {
		job(ctx)
	})
	if err != nil {
		return err
	}
	s.logger.Info("scheduler: job registered", slog.String("schedule", schedule))
	return nil
}

// Start begins the scheduler. It is non-blocking; call Stop to shut it down.
func (s *Scheduler) Start() {
	s.cron.Start()
	s.logger.Info("scheduler: started")
}

// Stop gracefully shuts down the scheduler, waiting for any running job to
// complete. It returns a context that is done when the stop is complete.
func (s *Scheduler) Stop() context.Context {
	s.logger.Info("scheduler: stopping")
	return s.cron.Stop()
}

// RunNow executes the job immediately in the calling goroutine, bypassing the
// cron schedule. Useful for running on startup.
func RunNow(ctx context.Context, job JobFunc) {
	job(ctx)
}

// cronLogger adapts slog to the cron.Logger interface.
type cronLogger struct {
	logger *slog.Logger
}

func (l *cronLogger) Printf(format string, v ...interface{}) {
	l.logger.Debug("cron: "+format, v...)
}
