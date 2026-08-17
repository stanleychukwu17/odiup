package worker

import (
	"context"
	"log/slog"

	"odiup/api/internal/config"
	"odiup/api/internal/db/queries"
	r2service "odiup/api/internal/service/r2"

	"github.com/hibiken/asynq"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/redis/go-redis/v9"
	"github.com/robfig/cron/v3"
)

// Task names
const (
	TaskCalculateFinalResult = "final_result:calculate"
)

// TaskProcessor defines the interface for our Asynq workers.
type TaskProcessor interface {
	Start() error
	Shutdown()
	ProcessTaskCalculateFinalResult(ctx context.Context, task *asynq.Task) error
}

type RedisTaskProcessor struct {
	server          *asynq.Server
	cron            *cron.Cron
	q               *queries.Queries
	pool            *pgxpool.Pool
	rdb             *redis.Client
	taskDistributor TaskDistributor
	cfg             *config.Config
	r2Svc           *r2service.R2Service
}

func NewRedisTaskProcessor(redisOpt asynq.RedisClientOpt, q *queries.Queries, pool *pgxpool.Pool, rdb *redis.Client, distributor TaskDistributor, cfg *config.Config, r2Svc *r2service.R2Service) TaskProcessor {
	server := asynq.NewServer(
		redisOpt,
		asynq.Config{
			Concurrency: 10,
			ErrorHandler: asynq.ErrorHandlerFunc(func(ctx context.Context, task *asynq.Task, err error) {
				slog.Error("process task failed", "type", task.Type(), "err", err)
			}),
		},
	)

	return &RedisTaskProcessor{
		server:          server,
		cron:            cron.New(),
		q:               q,
		pool:            pool,
		rdb:             rdb,
		taskDistributor: distributor,
		cfg:             cfg,
		r2Svc:           r2Svc,
	}
}

func (processor *RedisTaskProcessor) Start() error {
	mux := asynq.NewServeMux()
	mux.HandleFunc(TaskCalculateFinalResult, processor.ProcessTaskCalculateFinalResult)

	// Register cron rollup jobs with staggered schedules to spread DB load.
	// Each scope's zenith rollup also updates election_candidates.votes_count.
	// In development, set STATS_REFRESH_ENABLED=false in your .env to skip these
	// expensive full-table crons and rely only on event-driven updates.
	statsEnabled := config.GetEnv("STATS_REFRESH_ENABLED", "true") == "true"
	if !statsEnabled {
		slog.Warn("STATS_REFRESH_ENABLED=false — skipping all stats cron registration (dev mode)")
	} else {
		// processor.cron.AddFunc("*/10 * * * *", processor.ProcessRollupWard) // ward (zenith for ward-scoped elections)

	}

	// File Cleanup Worker (runs every hour)
	// processor.cron.AddFunc("@hourly", processor.ProcessFileCleanup)

	// Fallback Database File Cleanup Worker (runs once a week on Sunday at 2 AM)
	// processor.cron.AddFunc("0 2 * * 0", processor.ProcessFallbackFileCleanup)

	processor.cron.Start()
	slog.Info("cron rollup scheduler started")

	return processor.server.Start(mux)
}

func (processor *RedisTaskProcessor) Shutdown() {
	processor.cron.Stop()
	processor.server.Shutdown()
}
