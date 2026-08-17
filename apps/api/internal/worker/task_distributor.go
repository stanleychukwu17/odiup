package worker

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"time"

	"github.com/hibiken/asynq"
)

type CalculateFinalResultPayload struct {
	ElectionID    int64 `json:"election_id"`
	PollingUnitID int32 `json:"polling_unit_id"`
}

// TaskDistributor defines the interface for enqueueing tasks
type TaskDistributor interface {
	DistributeTaskCalculateFinalResult(ctx context.Context, payload *CalculateFinalResultPayload, opts ...asynq.Option) error
}

type RedisTaskDistributor struct {
	client *asynq.Client
}

func NewRedisTaskDistributor(redisOpt asynq.RedisClientOpt) TaskDistributor {
	client := asynq.NewClient(redisOpt)

	return &RedisTaskDistributor{
		client: client,
	}
}

func (processor *RedisTaskProcessor) ProcessTaskCalculateFinalResult(ctx context.Context, task *asynq.Task) error {
	// r := winningGroup.BaseResult
	// _, err = processor.q.UpsertPollingUnitFinalResult(ctx, queries.UpsertPollingUnitFinalResultParams{
	// 	ElectionID:               r.ElectionID,
	// 	ElectionGroupID:          r.ElectionGroupID,
	// 	PollingUnitID:            r.PollingUnitID,
	// 	StateID:                  r.StateID,
	// 	SenatorialDistrictID:     r.SenatorialDistrictID,
	// 	FederalConstituencyID:    r.FederalConstituencyID,
	// 	StateConstituencyID:      r.StateConstituencyID,
	// 	LgaID:                    r.LgaID,
	// 	WardID:                   r.WardID,
	// 	PollingUnitResultID:      pgtype.Int8{Int64: r.ID, Valid: true},
	// 	AccreditedVoters:         r.AccreditedVoters,
	// 	VotesCast:                r.VotesCast,
	// 	ValidVotes:               r.ValidVotes,
	// 	RejectedVotes:            r.RejectedVotes,
	// 	CandidateResults:         r.CandidateResults,
	// 	CandidateResultsLive:     r.CandidateResults, // mirrors final results until live tracking diverges
	// 	MatchingSubmissionsCount: int32(winningGroup.Count),
	// 	TotalSubmissionsCount:    int32(len(results)),
	// })

	return nil
}

func (distributor *RedisTaskDistributor) DistributeTaskCalculateFinalResult(ctx context.Context, payload *CalculateFinalResultPayload, opts ...asynq.Option) error {
	jsonPayload, err := json.Marshal(payload)
	if err != nil {
		return fmt.Errorf("failed to marshal task payload: %w", err)
	}

	// Build a unique key per (election, polling_unit) pair so duplicate uploads
	// within the debounce window are collapsed into a single task.
	uniqueKey := fmt.Sprintf("final_result:%d:%d", payload.ElectionID, payload.PollingUnitID)

	// Prepend our standard options so callers can still append their own overrides.
	defaults := []asynq.Option{
		asynq.ProcessIn(2 * time.Minute), // debounce: wait 2 min before executing
		asynq.Unique(2 * time.Minute),    // deduplicate within the debounce window
		asynq.MaxRetry(3),                // retry up to 3 times on failure
		asynq.Timeout(30 * time.Second),  // fail fast if the worker stalls
		asynq.TaskID(uniqueKey),          // deterministic ID aids deduplication
	}
	opts = append(defaults, opts...)

	task := asynq.NewTask(TaskCalculateFinalResult, jsonPayload, opts...)

	info, err := distributor.client.EnqueueContext(ctx, task)
	if err != nil {
		// Both ErrTaskIDConflict (same TaskID already queued) and ErrDuplicateTask
		// (from the Unique() option) are expected during the debounce window — not real errors.
		if errors.Is(err, asynq.ErrTaskIDConflict) || errors.Is(err, asynq.ErrDuplicateTask) {
			slog.Debug("final result task already queued, skipping duplicate",
				"election_id", payload.ElectionID, "polling_unit_id", payload.PollingUnitID)
			return nil
		}
		return fmt.Errorf("failed to enqueue task: %w", err)
	}

	slog.Info("enqueued task", "type", task.Type(), "queue", info.Queue, "max_retry", info.MaxRetry)
	return nil
}
