package queue

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"strings"
	"time"

	intelv1 "github.com/faleriver/recallvault/services/go-core/gen/intel/v1"
	"github.com/faleriver/recallvault/services/go-core/internal/ingest"
	"github.com/faleriver/recallvault/services/go-core/internal/realtime"
	"github.com/faleriver/recallvault/services/go-core/internal/storage"
	"github.com/faleriver/recallvault/services/go-core/internal/telemetry"
	"github.com/google/uuid"
	"github.com/redis/go-redis/v9"
	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/trace"
)

const (
	// StreamRealtime handles interactive captures (screenshots, Alt+S, paste) with <2s P95 target.
	StreamRealtime = "stream:ingest:realtime"
	// StreamBulk handles high-volume imports (folders, bookmarks.html) under RSS backpressure.
	StreamBulk = "stream:ingest:bulk"
	// StreamDLQ stores poison-pill messages that exceeded MaxAttempts for audit/retry.
	StreamDLQ = "stream:ingest:dlq"
	// ConsumerGroup is the shared Valkey Streams consumer group for Go workers.
	ConsumerGroup = "cg:workers"

	// PriorityRealtime routes an item to StreamRealtime.
	PriorityRealtime int16 = 1
	// PriorityBulk routes an item to StreamBulk.
	PriorityBulk int16 = 2

	defaultMaxAttempts = 3
)

// IngestMessage represents one queued item delivered from Valkey Streams.
type IngestMessage struct {
	Stream      string
	ID          string
	ItemID      string
	UserID      string
	Priority    int16
	Traceparent string
	Tracestate  string
}

// StreamsQueue manages dual-priority Valkey Streams enqueueing, consumer group setup, and XAUTOCLAIM.
type StreamsQueue struct {
	rdb *redis.Client
}

// NewStreamsQueue creates a StreamsQueue over an existing go-redis client.
func NewStreamsQueue(rdb *redis.Client) *StreamsQueue {
	return &StreamsQueue{rdb: rdb}
}

// EnsureGroups idempotently creates ConsumerGroup on both realtime and bulk streams.
func (q *StreamsQueue) EnsureGroups(ctx context.Context) error {
	for _, stream := range []string{StreamRealtime, StreamBulk} {
		err := q.rdb.XGroupCreateMkStream(ctx, stream, ConsumerGroup, "0").Err()
		if err != nil && !strings.Contains(err.Error(), "BUSYGROUP") {
			return fmt.Errorf("create consumer group on %s: %w", stream, err)
		}
	}
	return nil
}

// StreamLengths returns current XLEN for realtime, bulk, and DLQ streams for Prometheus telemetry.
func (q *StreamsQueue) StreamLengths(ctx context.Context) (realtimeLen, bulkLen, dlqLen int64) {
	if q == nil || q.rdb == nil {
		return 0, 0, 0
	}
	pipe := q.rdb.Pipeline()
	rtCmd := pipe.XLen(ctx, StreamRealtime)
	bkCmd := pipe.XLen(ctx, StreamBulk)
	dlqCmd := pipe.XLen(ctx, StreamDLQ)
	_, _ = pipe.Exec(ctx)
	return rtCmd.Val(), bkCmd.Val(), dlqCmd.Val()
}

// Enqueue publishes an ingestion job onto either the realtime or bulk stream,
// propagating W3C traceparent/tracestate fields when OpenTelemetry tracing is active.
func (q *StreamsQueue) Enqueue(ctx context.Context, priority int16, itemID, userID string) (string, error) {
	stream := StreamRealtime
	if priority == PriorityBulk {
		stream = StreamBulk
	}
	values := map[string]any{
		"item_id":  itemID,
		"user_id":  userID,
		"priority": priority,
	}
	if tp, ts := telemetry.InjectTraceFields(ctx); tp != "" {
		values["traceparent"] = tp
		if ts != "" {
			values["tracestate"] = ts
		}
	}
	return q.rdb.XAdd(ctx, &redis.XAddArgs{
		Stream: stream,
		Values: values,
	}).Result()
}

// AutoClaimStale reclaims orphaned Pending Entry List (PEL) messages left by crashed workers.
func (q *StreamsQueue) AutoClaimStale(
	ctx context.Context,
	stream, consumer string,
	minIdle time.Duration,
	count int64,
) ([]IngestMessage, error) {
	msgs, _, err := q.rdb.XAutoClaim(ctx, &redis.XAutoClaimArgs{
		Stream:   stream,
		Group:    ConsumerGroup,
		Consumer: consumer,
		MinIdle:  minIdle,
		Start:    "0-0",
		Count:    count,
	}).Result()
	if err != nil {
		if strings.Contains(err.Error(), "NOGROUP") {
			return nil, nil
		}
		return nil, fmt.Errorf("xautoclaim %s: %w", stream, err)
	}
	return parseStreamMessages(stream, msgs), nil
}

// ReadBatch fetches new messages from a specific stream for consumer.
func (q *StreamsQueue) ReadBatch(
	ctx context.Context,
	stream, consumer string,
	count int64,
	block time.Duration,
) ([]IngestMessage, error) {
	res, err := q.rdb.XReadGroup(ctx, &redis.XReadGroupArgs{
		Group:    ConsumerGroup,
		Consumer: consumer,
		Streams:  []string{stream, ">"},
		Count:    count,
		Block:    block,
	}).Result()
	if err != nil {
		if errors.Is(err, redis.Nil) {
			return nil, nil
		}
		return nil, err
	}
	var out []IngestMessage
	for _, s := range res {
		out = append(out, parseStreamMessages(s.Stream, s.Messages)...)
	}
	return out, nil
}

// Ack acknowledges processed messages in Valkey Streams.
func (q *StreamsQueue) Ack(ctx context.Context, stream string, ids ...string) error {
	if len(ids) == 0 {
		return nil
	}
	return q.rdb.XAck(ctx, stream, ConsumerGroup, ids...).Err()
}

// MoveToDLQ records a permanently failed message on StreamDLQ and acknowledges it on its source stream.
func (q *StreamsQueue) MoveToDLQ(ctx context.Context, msg IngestMessage, reason string) error {
	if err := q.rdb.XAdd(ctx, &redis.XAddArgs{
		Stream: StreamDLQ,
		Values: map[string]any{
			"source_stream": msg.Stream,
			"source_id":     msg.ID,
			"item_id":       msg.ItemID,
			"user_id":       msg.UserID,
			"error":         reason,
		},
	}).Err(); err != nil {
		return fmt.Errorf("push dlq: %w", err)
	}
	return q.Ack(ctx, msg.Stream, msg.ID)
}

func parseStreamMessages(stream string, raw []redis.XMessage) []IngestMessage {
	prio := PriorityRealtime
	if stream == StreamBulk {
		prio = PriorityBulk
	}
	out := make([]IngestMessage, 0, len(raw))
	for _, m := range raw {
		itemID, _ := m.Values["item_id"].(string)
		userID, _ := m.Values["user_id"].(string)
		if itemID == "" {
			continue
		}
		tp, _ := m.Values["traceparent"].(string)
		ts, _ := m.Values["tracestate"].(string)
		out = append(out, IngestMessage{
			Stream:      stream,
			ID:          m.ID,
			ItemID:      itemID,
			UserID:      userID,
			Priority:    prio,
			Traceparent: tp,
			Tracestate:  ts,
		})
	}
	return out
}

// Worker consumes Valkey Streams with priority scheduling, XAUTOCLAIM recovery,
// adaptive RSS backpressure, and graceful shutdown draining.
type Worker struct {
	consumerID          string
	queue               *StreamsQueue
	repo                *storage.Repo
	blobs               *storage.LocalBlobStore
	intel               intelv1.IntelligenceServiceClient
	hub                 *realtime.Hub
	logger              *slog.Logger
	batchSize           int64
	claimIdle           time.Duration
	backpressureRSSByte uint64
	onItemsReady        func(userID string, count int)
}

// WorkerConfig configures a Go ingestion worker.
type WorkerConfig struct {
	ConsumerID          string
	Queue               *StreamsQueue
	Repo                *storage.Repo
	Blobs               *storage.LocalBlobStore
	IntelClient         intelv1.IntelligenceServiceClient
	Hub                 *realtime.Hub
	Logger              *slog.Logger
	BatchSize           int64
	ClaimIdle           time.Duration
	BackpressureRSSByte uint64
	OnItemsReady        func(userID string, count int)
}

// NewWorker initializes a Streams Worker.
func NewWorker(cfg WorkerConfig) *Worker {
	if cfg.ConsumerID == "" {
		cfg.ConsumerID = "worker-" + uuid.NewString()[:8]
	}
	if cfg.Logger == nil {
		cfg.Logger = slog.Default()
	}
	if cfg.BatchSize <= 0 {
		cfg.BatchSize = 8
	}
	if cfg.ClaimIdle <= 0 {
		cfg.ClaimIdle = 30 * time.Second
	}
	if cfg.BackpressureRSSByte == 0 {
		cfg.BackpressureRSSByte = 1250 << 20
	}
	return &Worker{
		consumerID:          cfg.ConsumerID,
		queue:               cfg.Queue,
		repo:                cfg.Repo,
		blobs:               cfg.Blobs,
		intel:               cfg.IntelClient,
		hub:                 cfg.Hub,
		logger:              cfg.Logger,
		batchSize:           cfg.BatchSize,
		claimIdle:           cfg.ClaimIdle,
		backpressureRSSByte: cfg.BackpressureRSSByte,
		onItemsReady:        cfg.OnItemsReady,
	}
}

// Run loops until ctx is cancelled, draining any in-flight batch before returning.
func (w *Worker) Run(ctx context.Context) error {
	if err := w.queue.EnsureGroups(ctx); err != nil {
		return err
	}
	w.logger.Info("go-core worker loop started", "consumer", w.consumerID)

	lastClaimCheck := time.Time{}
	lastTelemetryCheck := time.Time{}
	bulkThrottled := false

	for {
		if ctx.Err() != nil {
			w.logger.Info("go-core worker drained and stopped", "consumer", w.consumerID)
			return nil
		}

		// Periodically reclaim crashed workers' stale pending messages via XAUTOCLAIM.
		if time.Since(lastClaimCheck) >= w.claimIdle/2 {
			lastClaimCheck = time.Now()
			for _, stream := range []string{StreamRealtime, StreamBulk} {
				reclaimed, err := w.queue.AutoClaimStale(ctx, stream, w.consumerID, w.claimIdle, w.batchSize)
				if err != nil {
					if ctx.Err() != nil {
						return nil
					}
					w.logger.Warn("xautoclaim error", "stream", stream, "error", err)
					continue
				}
				if len(reclaimed) > 0 {
					w.logger.Info("reclaimed stale pending messages", "stream", stream, "count", len(reclaimed))
					w.processMessages(reclaimed)
				}
			}
		}

		// Periodically probe py-intel RSS for adaptive bulk backpressure.
		if w.intel != nil && time.Since(lastTelemetryCheck) >= 3*time.Second {
			lastTelemetryCheck = time.Now()
			tCtx, cancel := context.WithTimeout(ctx, 500*time.Millisecond)
			tel, err := w.intel.GetWorkerTelemetry(tCtx, &intelv1.GetWorkerTelemetryRequest{})
			cancel()
			if err == nil {
				bulkThrottled = tel.GetRssMemoryBytes() > w.backpressureRSSByte || tel.GetModelsDownloading()
			}
		}

		// 1. Always prioritize realtime stream first (short 300ms block).
		rtMsgs, err := w.queue.ReadBatch(ctx, StreamRealtime, w.consumerID, w.batchSize, 300*time.Millisecond)
		if err != nil {
			if ctx.Err() != nil {
				return nil
			}
			w.logger.Warn("read realtime stream failed", "error", err)
			time.Sleep(500 * time.Millisecond)
			continue
		}
		if len(rtMsgs) > 0 {
			w.processMessages(rtMsgs)
			continue
		}

		// 2. Drain bulk stream only when realtime is idle and py-intel RSS is healthy.
		if bulkThrottled {
			time.Sleep(250 * time.Millisecond)
			continue
		}
		bulkMsgs, err := w.queue.ReadBatch(ctx, StreamBulk, w.consumerID, w.batchSize, 200*time.Millisecond)
		if err != nil {
			if ctx.Err() != nil {
				return nil
			}
			w.logger.Warn("read bulk stream failed", "error", err)
			time.Sleep(500 * time.Millisecond)
			continue
		}
		if len(bulkMsgs) > 0 {
			w.processMessages(bulkMsgs)
		}
	}
}

// processMessages executes one batch using a detached drain context so graceful shutdown
// never leaves a half-committed item in PostgreSQL, preserving W3C trace context from Valkey Streams.
func (w *Worker) processMessages(msgs []IngestMessage) {
	baseCtx := context.Background()
	var extraLinks []trace.Link
	parentFound := false
	for _, m := range msgs {
		if m.Traceparent == "" {
			continue
		}
		extracted := telemetry.ExtractTraceFields(context.Background(), m.Traceparent, m.Tracestate)
		if !parentFound {
			baseCtx = extracted
			parentFound = true
		} else if sc := trace.SpanContextFromContext(extracted); sc.IsValid() {
			extraLinks = append(extraLinks, trace.Link{SpanContext: sc})
		}
	}

	drainCtx, cancel := context.WithTimeout(baseCtx, 2*time.Minute)
	defer cancel()

	if telemetry.IsEnabled() {
		spanOpts := []trace.SpanStartOption{
			trace.WithSpanKind(trace.SpanKindConsumer),
			trace.WithAttributes(
				attribute.String("messaging.system", "valkey_streams"),
				attribute.String("messaging.consumer", w.consumerID),
				attribute.Int("messaging.batch.size", len(msgs)),
			),
		}
		if len(extraLinks) > 0 {
			spanOpts = append(spanOpts, trace.WithLinks(extraLinks...))
		}
		var span trace.Span
		drainCtx, span = telemetry.Tracer().Start(drainCtx, "worker.process_batch", spanOpts...)
		defer span.End()
	}

	type loadedMsg struct {
		msg      IngestMessage
		detail   storage.ItemDetail
		attempts int
	}

	batch := make([]loadedMsg, 0, len(msgs))
	pbItems := make([]*intelv1.AnalyzeItemInput, 0, len(msgs))

	for _, m := range msgs {
		detail, err := w.repo.GetItemForWorker(drainCtx, m.ItemID)
		if err != nil {
			if errors.Is(err, storage.ErrNotFound) {
				// Item was deleted before processing; acknowledge and skip.
				_ = w.queue.Ack(drainCtx, m.Stream, m.ID)
				continue
			}
			w.logger.Error("load item for worker failed", "item_id", m.ItemID, "error", err)
			continue
		}

		attempts, err := w.repo.MarkItemProcessing(drainCtx, m.ItemID)
		if err != nil {
			w.logger.Warn("mark processing failed", "item_id", m.ItemID, "error", err)
		}
		w.publishEvent(drainCtx, realtime.Event{
			Type:         "item.processing",
			UserID:       detail.UserID,
			ItemID:       detail.ID,
			IngestStatus: "processing",
		})

		var imgBytes []byte
		runOCR := false
		if detail.StorageKey != nil && *detail.StorageKey != "" &&
			detail.MIMEType != nil && strings.HasPrefix(*detail.MIMEType, "image/") {
			f, openErr := w.blobs.Open(*detail.StorageKey)
			if openErr == nil {
				resized, prepErr := ingest.PrepareAnalysisJPEG(f, ingest.DefaultAnalysisMaxDim)
				_ = f.Close()
				if prepErr == nil {
					imgBytes = resized
					runOCR = true
				} else {
					w.logger.Warn("prepare analysis jpeg failed", "item_id", detail.ID, "error", prepErr)
				}
			}
		}

		textContent := strings.TrimSpace(detail.Title + "\n" + detail.CleanMarkdown)
		pbItems = append(pbItems, &intelv1.AnalyzeItemInput{
			ItemId:      detail.ID,
			Kind:        detail.Kind,
			ImageBytes:  imgBytes,
			TextContent: textContent,
			RunOcr:      runOCR,
		})
		batch = append(batch, loadedMsg{msg: m, detail: detail, attempts: attempts})
	}

	if len(batch) == 0 {
		return
	}

	resp, err := w.intel.AnalyzeBatch(drainCtx, &intelv1.AnalyzeBatchRequest{Items: pbItems})
	if err != nil {
		w.logger.Error("py-intel AnalyzeBatch RPC failed", "count", len(batch), "error", err)
		for _, b := range batch {
			w.handleFailure(drainCtx, b.msg, b.detail.UserID, b.attempts, err.Error())
		}
		return
	}

	resultsByID := make(map[string]*intelv1.AnalyzeItemResult, len(resp.GetResults()))
	for _, r := range resp.GetResults() {
		resultsByID[r.GetItemId()] = r
	}

	readyByUser := make(map[string]int)
	for _, b := range batch {
		res, ok := resultsByID[b.detail.ID]
		if !ok {
			w.handleFailure(drainCtx, b.msg, b.detail.UserID, b.attempts, "missing result from py-intel")
			continue
		}
		if res.GetErrorMessage() != "" {
			w.handleFailure(drainCtx, b.msg, b.detail.UserID, b.attempts, res.GetErrorMessage())
			continue
		}

		combinedForFTS := strings.Join([]string{
			b.detail.Title,
			res.GetOcrText(),
			b.detail.CleanMarkdown,
		}, " ")
		ftsTokens := ingest.TokenizeBilingual(combinedForFTS)

		summary := b.detail.SummarySnippet
		if summary == "" {
			rawSummary := strings.TrimSpace(res.GetOcrText())
			if rawSummary == "" {
				rawSummary = strings.TrimSpace(b.detail.CleanMarkdown)
			}
			if len([]rune(rawSummary)) > 240 {
				rawSummary = string([]rune(rawSummary)[:240]) + "..."
			}
			summary = rawSummary
		}

		update := storage.AnalysisUpdate{
			ItemID:         b.detail.ID,
			UserID:         b.detail.UserID,
			OCRText:        res.GetOcrText(),
			CleanMarkdown:  b.detail.CleanMarkdown,
			SummarySnippet: summary,
			FTSTokens:      ftsTokens,
			TextVec:        res.GetTextVec(),
			ImageVec:       res.GetImageVec(),
			ModelVersion:   res.GetModelVersion(),
		}
		if saveErr := w.repo.SaveAnalysisResult(drainCtx, update); saveErr != nil {
			w.handleFailure(drainCtx, b.msg, b.detail.UserID, b.attempts, saveErr.Error())
			continue
		}
		if ackErr := w.queue.Ack(drainCtx, b.msg.Stream, b.msg.ID); ackErr != nil {
			w.logger.Warn("xack failed after db commit", "item_id", b.detail.ID, "error", ackErr)
		}

		ocrPrev := res.GetOcrText()
		if len([]rune(ocrPrev)) > 240 {
			ocrPrev = string([]rune(ocrPrev)[:240])
		}
		w.publishEvent(drainCtx, realtime.Event{
			Type:         "item.ready",
			UserID:       b.detail.UserID,
			ItemID:       b.detail.ID,
			IngestStatus: "ready",
			OCRPreview:   ocrPrev,
		})
		readyByUser[b.detail.UserID]++
	}
	if w.onItemsReady != nil {
		for uid, count := range readyByUser {
			w.onItemsReady(uid, count)
		}
	}
}

func (w *Worker) handleFailure(ctx context.Context, msg IngestMessage, userID string, attempts int, reason string) {
	moveToDLQ := attempts >= defaultMaxAttempts
	if err := w.repo.MarkItemFailed(ctx, msg.ItemID, reason, moveToDLQ); err != nil {
		w.logger.Error("mark item failed db error", "item_id", msg.ItemID, "error", err)
	}
	if moveToDLQ {
		if err := w.queue.MoveToDLQ(ctx, msg, reason); err != nil {
			w.logger.Error("move item to dlq failed", "item_id", msg.ItemID, "error", err)
		}
		w.publishEvent(ctx, realtime.Event{
			Type:         "item.failed",
			UserID:       userID,
			ItemID:       msg.ItemID,
			IngestStatus: "failed",
			ErrorMessage: reason,
		})
	}
	// If attempts < defaultMaxAttempts, leave unacked so XAUTOCLAIM retries cleanly after ClaimIdle.
}

func (w *Worker) publishEvent(ctx context.Context, evt realtime.Event) {
	if w.hub != nil {
		w.hub.Publish(ctx, evt)
	}
}
