// Command worker runs North's background jobs.
//
// A separate binary from the web server, sharing the same code. Video analysis
// takes minutes and holds a provider connection open; running it inside the web
// process would mean a deploy interrupts work in flight, and one slow job would
// compete with request handling for the same connection pool.
package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"os"
	"os/signal"
	"strings"
	"syscall"
	"time"

	"github.com/google/uuid"
	"github.com/joho/godotenv"

	"github.com/NorthAIProject/north-client/internal/achievements"
	"github.com/NorthAIProject/north-client/internal/activity"
	"github.com/NorthAIProject/north-client/internal/ai"
	"github.com/NorthAIProject/north-client/internal/ai/providers"
	"github.com/NorthAIProject/north-client/internal/aiconsent"
	"github.com/NorthAIProject/north-client/internal/analytics"
	"github.com/NorthAIProject/north-client/internal/apns"
	"github.com/NorthAIProject/north-client/internal/awards"
	"github.com/NorthAIProject/north-client/internal/biometrics"
	"github.com/NorthAIProject/north-client/internal/caffeine"
	"github.com/NorthAIProject/north-client/internal/calculator"
	"github.com/NorthAIProject/north-client/internal/checkins"
	"github.com/NorthAIProject/north-client/internal/coach"
	"github.com/NorthAIProject/north-client/internal/config"
	"github.com/NorthAIProject/north-client/internal/conversations"
	"github.com/NorthAIProject/north-client/internal/crews"
	"github.com/NorthAIProject/north-client/internal/dailyposts"
	"github.com/NorthAIProject/north-client/internal/decisions"
	"github.com/NorthAIProject/north-client/internal/documents"
	"github.com/NorthAIProject/north-client/internal/exercises"
	"github.com/NorthAIProject/north-client/internal/fasting"
	"github.com/NorthAIProject/north-client/internal/firstweek"
	"github.com/NorthAIProject/north-client/internal/firstweek/logproofs"
	"github.com/NorthAIProject/north-client/internal/fitness/strava"
	"github.com/NorthAIProject/north-client/internal/goals"
	"github.com/NorthAIProject/north-client/internal/habits"
	"github.com/NorthAIProject/north-client/internal/health"
	"github.com/NorthAIProject/north-client/internal/horizon"
	"github.com/NorthAIProject/north-client/internal/hydration"
	"github.com/NorthAIProject/north-client/internal/inbox"
	"github.com/NorthAIProject/north-client/internal/insights"
	"github.com/NorthAIProject/north-client/internal/integrations"
	"github.com/NorthAIProject/north-client/internal/jobs"
	"github.com/NorthAIProject/north-client/internal/lifts"
	"github.com/NorthAIProject/north-client/internal/lighterday"
	"github.com/NorthAIProject/north-client/internal/mcpauth"
	"github.com/NorthAIProject/north-client/internal/meals"
	"github.com/NorthAIProject/north-client/internal/media"
	"github.com/NorthAIProject/north-client/internal/medications"
	"github.com/NorthAIProject/north-client/internal/memories"
	"github.com/NorthAIProject/north-client/internal/messaging"
	"github.com/NorthAIProject/north-client/internal/messaging/telegram"
	"github.com/NorthAIProject/north-client/internal/milestones"
	"github.com/NorthAIProject/north-client/internal/mind"
	"github.com/NorthAIProject/north-client/internal/moderation"
	"github.com/NorthAIProject/north-client/internal/news"
	"github.com/NorthAIProject/north-client/internal/notifications"
	"github.com/NorthAIProject/north-client/internal/nudges"
	"github.com/NorthAIProject/north-client/internal/outreach"
	"github.com/NorthAIProject/north-client/internal/preferences"
	"github.com/NorthAIProject/north-client/internal/progresschecks"
	"github.com/NorthAIProject/north-client/internal/push"
	"github.com/NorthAIProject/north-client/internal/quota"
	"github.com/NorthAIProject/north-client/internal/reports"
	"github.com/NorthAIProject/north-client/internal/screentime"
	"github.com/NorthAIProject/north-client/internal/shared/database"
	"github.com/NorthAIProject/north-client/internal/shared/lifecycle"
	"github.com/NorthAIProject/north-client/internal/shared/metrics"
	"github.com/NorthAIProject/north-client/internal/shared/profiling"
	"github.com/NorthAIProject/north-client/internal/sleep"
	"github.com/NorthAIProject/north-client/internal/soreness"
	"github.com/NorthAIProject/north-client/internal/spend"
	"github.com/NorthAIProject/north-client/internal/stats"
	"github.com/NorthAIProject/north-client/internal/supplements"
	appsync "github.com/NorthAIProject/north-client/internal/sync"
	"github.com/NorthAIProject/north-client/internal/users"
	"github.com/NorthAIProject/north-client/internal/vault"
	vaultdb "github.com/NorthAIProject/north-client/internal/vault/db"
	"github.com/NorthAIProject/north-client/internal/watches"
	"github.com/NorthAIProject/north-client/internal/weekly"
	"github.com/NorthAIProject/north-client/internal/workouts"
)

// migrationWait outlasts the migrate hook, which has five minutes, and the wait
// for its sync to begin. It stays under jobs.LivenessThreshold, past which the
// kubelet would restart a worker that is only waiting.
const migrationWait = 10 * time.Minute

func main() {
	if err := run(); err != nil {
		fmt.Fprintf(os.Stderr, "fatal: %v\n", err)
		os.Exit(1)
	}
}

func run() error {
	_ = godotenv.Load()

	cfg, err := config.Load()
	if err != nil {
		return err
	}

	log := newLogger(cfg)
	slog.SetDefault(log)

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	if cfg.AutoMigrate {
		if migrateErr := database.Migrate(ctx, cfg.DatabaseURL); migrateErr != nil {
			return fmt.Errorf("database migrations: %w", migrateErr)
		}
		log.Info("database migrations applied")
	}

	pool, err := database.Connect(ctx, cfg.DatabaseURL)
	if err != nil {
		return err
	}
	defer pool.Close()

	// Every provider client is wrapped so a call cannot reach a model without
	// being recorded. Built before the registry because the registry only
	// wraps what is registered after it is told where to write.
	spendMeter := spend.NewMeter(spend.NewRepository(pool).WithLogger(log))

	aiOpts := cfg.AI.ProviderOptions(cfg.Env)
	aiOpts.Meter = spendMeter
	aiConsent := aiconsent.Checker(pool, cfg.AI.ConsentRequired)
	aiOpts.Consent = aiConsent

	registry, err := providers.Build(ctx, aiOpts)
	if err != nil {
		return err
	}
	cfg.AI.LogReady(log, registry)

	// One runner for the process. Every AI call the worker makes goes through
	// it, so a provider that is rate limited costs a fallback rather than a
	// failed job.
	runner := ai.NewRunner(registry, cfg.AI.ChainSet())

	storage, err := media.NewS3Storage(ctx, media.S3Options{
		Endpoint:     cfg.Storage.Endpoint,
		Region:       cfg.Storage.Region,
		Bucket:       cfg.Storage.Bucket,
		AccessKey:    cfg.Storage.AccessKey,
		SecretKey:    cfg.Storage.SecretKey,
		UsePathStyle: cfg.Storage.UsePathStyle,
	})
	if err != nil {
		return err
	}

	queue := jobs.NewQueue(pool)

	mediaSvc := media.NewService(media.Options{
		Repository: media.NewRepository(pool),
		Storage:    storage,
		Queue:      queue,
		Registry:   registry,
		Provider:   cfg.AI.UploadProvider,
		Model:      cfg.AI.Model,
		Vision:     media.VisionFrom(registry),
	})
	mediaSvc.WithConsent(aiconsent.Checker(pool, cfg.AI.ConsentRequired))

	memoryExtract := &memories.ExtractionService{
		Memories:      memories.NewService(memories.NewRepository(pool)),
		Conversations: conversations.NewService(conversations.NewRepository(pool)),
		Extractor: &memories.AIExtractor{
			Runner: runner,
			Model:  cfg.AI.FastModel,
		},
		Log: log,
	}

	// The worker refreshes Strava tokens, so it needs the same key the web
	// process seals them with. A deployment that gave one process the key and
	// not the other would have syncs failing on rows they cannot decrypt.
	sealer, err := cfg.Encryption.Sealer()
	if err != nil {
		return err
	}

	// Strava syncs run here rather than in the request that triggered them,
	// so a slow or rate-limited provider never holds a page open.
	biometricSvc := biometrics.NewService(biometrics.NewRepository(pool))
	// Imported workouts and check-ins from Telegram are achievements too.
	achievementSvc := achievements.NewService(achievements.NewRepository(pool))
	// Badges checked after the writes this process makes (imports, Telegram,
	// the coach), and swept nightly.
	awardsSvc := awards.NewService(awards.NewRepository(pool))
	activitySvc := activity.NewService(activity.NewRepository(pool), biometricSvc).WithAchievements(achievementSvc).WithAwards(awardsSvc)
	stravaRepo := strava.NewRepository(pool, sealer)
	stravaSvc := strava.NewService(strava.Options{
		Repository:   stravaRepo,
		Activity:     activitySvc,
		Biometrics:   biometricSvc,
		Queue:        queue,
		ClientID:     cfg.StravaClientID,
		ClientSecret: cfg.StravaClientSecret,
		BaseURL:      cfg.BaseURL,
	})

	// Strava has no webhook and nothing else puts a sync on a timer, so
	// without this sweep an athlete's activities arrive only on the day they
	// remember to press Sync now.
	stravaSweeper := strava.NewSweeper(stravaRepo, queue, 0, log)

	// Documents are parsed and chunked here rather than during the upload:
	// indexing one file is bounded work, rebuilding a library is not, and
	// neither belongs in the time somebody spends watching a spinner.
	documentRepo := documents.NewRepository(pool)
	documentIndexer := documents.NewIndexer(documentRepo, storage).WithEmbeddingQueue(queue)

	// Semantic retrieval is optional. With no provider configured this is nil,
	// the job does nothing, and retrieval stays full-text — which is a complete
	// feature, not a degraded one.
	embedClient, err := providers.Embedder(registry, providers.EmbedderOptions{
		Provider:   cfg.Embedding.Provider,
		Model:      cfg.Embedding.Model,
		Dimensions: cfg.Embedding.Dimensions,
		Meter:      spendMeter,
		Consent:    aiConsent,
	})
	if err != nil {
		return err
	}
	documentEmbedder := documents.NewEmbedder(documentRepo, embedClient, log)
	embedModel := ""
	if embedClient != nil {
		embedModel = embedClient.EmbedModel()
	}
	embedSweeper := documents.NewEmbedSweeper(documentRepo, queue, embedModel, log)

	vaultSvc := vault.NewService(vault.Options{
		Repository: vault.NewRepository(vaultdb.New(pool)),
		Documents:  documents.NewService(documentRepo, storage, queue),
		Queue:      queue,
	})

	// The worker gets its own registry and listener: it is a separate process,
	// and a scrape of the web process says nothing about whether jobs are
	// failing over here.
	var metricsReg *metrics.Registry
	if cfg.MetricsListenAddr != "" {
		metricsReg = metrics.New()
		metricsReg.WatchPool(func() metrics.PoolStats { return database.PoolStats(pool) })
	}
	worker := jobs.NewWorker(queue, log).WithMetrics(metricsReg)

	if metricsReg != nil {
		metricsSrv := &http.Server{
			Addr:              cfg.MetricsListenAddr,
			Handler:           worker.ProbeHandler(metricsReg.Handler()),
			ReadHeaderTimeout: 5 * time.Second,
		}
		go func() {
			log.Info("metrics listening", slog.String("addr", metricsSrv.Addr))
			if err := metricsSrv.ListenAndServe(); err != nil && !errors.Is(err, http.ErrServerClosed) {
				log.Error("metrics listener stopped", slog.Any("error", err))
			}
		}()
		defer func() { _ = metricsSrv.Close() }()
	}

	if cfg.PprofListenAddr != "" {
		defer profiling.Start(cfg.PprofListenAddr, log)()
	}

	worker.Register(jobs.KindAnalyzeFormVideo, mediaSvc.AnalyzeVideo)
	worker.Register(jobs.KindExtractMemories, memoryExtract.HandleExtractJob)
	worker.Register(jobs.KindSyncStrava, syncStravaHandler(stravaSvc))
	worker.Register(jobs.KindSweepStrava, stravaSweeper.HandleSweep)
	worker.Register(jobs.KindIndexDocument, documentIndexer.HandleIndexDocument)
	worker.Register(jobs.KindReindexUser, documentIndexer.HandleReindexUser)
	worker.Register(jobs.KindEmbedChunks, documentEmbedder.HandleEmbedJob)
	worker.Register(jobs.KindSweepEmbeddings, embedSweeper.HandleSweep)
	worker.Register(jobs.KindSyncVault, vaultSvc.HandleSyncJob)

	// The weekly review is generated here, so the week's records have to be
	// readable here. The web process wires the same loader for the same reason;
	// wiring it in only one of them would give a report whose content depended
	// on which process happened to pick the job up.
	//
	// Dashboard is deliberately nil: it backs insights.Timeline, which is the
	// activity feed on a page, and a review never asks for it. Building the
	// dashboard here would drag in workouts and conversations to serve a call
	// that is never made.
	goalSvc := goals.NewService(goals.NewRepository(pool)).WithAchievements(achievementSvc).WithAwards(awardsSvc)
	checkinSvc := checkins.NewService(checkins.NewRepository(pool), goalSvc).WithAchievements(achievementSvc).WithAwards(awardsSvc)
	userSvc := users.NewService(users.NewRepository(pool))
	calculatorSvc := calculator.NewService(calculator.NewRepository(pool), biometricSvc)
	mealsRepo := meals.NewRepository(pool)

	// Named because two things read it now: the weekly review's context, and
	// the digest sweep below. Food and MacroGoals are here for the digest's
	// nutrition score — the review context does not ask for them, but a
	// second insights service built to add two fields would be a second set
	// of connections and a second place for the two to drift.
	insightsSvc := insights.NewService(insights.Options{
		CheckIns:   checkinSvc,
		Hydration:  hydration.NewService(hydration.NewRepository(pool)),
		Sleep:      sleep.NewService(sleep.NewRepository(pool)),
		Habits:     habits.NewService(habits.NewRepository(pool)),
		Goals:      goalSvc,
		Mind:       mind.NewService(mind.NewRepository(pool), checkinSvc),
		Activity:   activitySvc,
		Food:       meals.NewFoodLogService(mealsRepo),
		MacroGoals: calculatorSvc,
		SiteURL:    cfg.BaseURL,
	})

	reviewContext := reports.NewInsightsContext(
		insightsSvc,
		meals.NewTrackMealProgressService(meals.NewFoodLogService(mealsRepo), calculatorSvc),
		memories.NewService(memories.NewRepository(pool)),
	)

	// The briefing is written here; if Telegram is configured it also leaves
	// the app. Coach is not wired: Notify only needs links and a transport.
	// Held as the concrete service rather than as reports.Notifier: the
	// briefing has only words to send, while the digest carries a rendered
	// card, and the two need different methods off the same fan-out.
	var messagingSvc *messaging.Service
	if cfg.Telegram.Enabled() {
		messagingSvc = messaging.NewService(messaging.Options{
			Links:     messaging.NewRepository(pool),
			Transport: telegram.NewClient(cfg.Telegram.BotToken),
			Log:       log,
		})
	}

	// A nil *messaging.Service is not a nil reports.Notifier, so the interface
	// is only given a value when there is really one to give. Without this the
	// briefing would call through a nil pointer instead of doing nothing.
	var briefingNotify reports.Notifier
	if messagingSvc != nil {
		briefingNotify = messagingSvc
	}

	reportSvc := reports.NewService(reports.Options{
		Repository: reports.NewRepository(pool),
		Users:      userSvc,
		Queue:      queue,
		Client:     reports.ClientFromChain(runner),
		Context:    reviewContext,
		FastModel:  cfg.AI.FastModel,
		Notify:     briefingNotify,
	})
	reportSvc.WithConsent(aiconsent.Checker(pool, cfg.AI.ConsentRequired))
	worker.Register(jobs.KindWeeklyReview, reportSvc.HandleGenerateJob)

	// The same handler: a briefing and a review differ in prompt, model and
	// period, all of which are already on the row the payload names.
	worker.Register(jobs.KindDailyBriefing, reportSvc.HandleGenerateJob)

	notificationSvc := notifications.NewService(notifications.NewRepository(pool))

	// Writes the week that just closed for whoever asked for it. Hourly rather
	// than weekly because Monday morning happens at twenty-odd different
	// instants around the world, and this is the sweep that catches each one.
	worker.Register(jobs.KindSweepReports,
		reports.NewSweeper(reportSvc, userSvc, notificationSvc, log).HandleSweep)

	// And the same again for the morning briefing, hourly for the same reason.
	worker.Register(jobs.KindSweepBriefings,
		reports.NewBriefingSweeper(reportSvc, userSvc, notificationSvc, log).HandleSweep)

	// The numbers, on whatever cadence each person asked for. Hourly like the
	// two above, and for the third time for the same reason: everybody's
	// morning is a different instant.
	//
	// This one sends inline rather than enqueueing per account, because it
	// costs queries rather than a generation. That is also why it may default
	// to on where the two above must not.
	var digestNotify insights.DigestNotifier
	if messagingSvc != nil {
		digestNotify = messagingSvc
	}

	// A life area on track four weeks running is an achievement friends can
	// see under the streaks they share.
	worker.Register(jobs.KindSweepAreaStreaks,
		insights.NewAreaStreakSweeper(userSvc, insightsSvc, achievementSvc, log).HandleSweep)

	// A crew challenge met last week is recorded on Monday morning, which is
	// what pays its XP.
	worker.Register(jobs.KindSweepCrewChallenges,
		crews.NewChallengeSweeper(userSvc,
			crews.NewService(crews.NewRepository(pool), crews.CheckInsFrom(checkinSvc), crews.WorkoutsFrom(activitySvc)),
			achievementSvc, log).WithAwards(awardsSvc).HandleSweep)

	// The nightly safety net for badges, and the daily rarity recount.
	worker.Register(jobs.KindSweepBadges, awards.NewSweeper(userSvc, awardsSvc, log).HandleSweep)
	worker.Register(jobs.KindSweepRarity, awardsSvc.HandleRarity)

	worker.Register(jobs.KindSweepDigests,
		insights.NewDigestSweeper(insights.DigestSweeperOptions{
			Accounts: userSvc,
			Prefs:    notificationSvc,
			Ledger:   notifications.NewRepository(pool),
			Digester: insightsSvc,
			Notify:   digestNotify,
			Log:      log,
		}).HandleSweep)

	// The coach enqueues extraction only once a thread reaches four messages,
	// from inside the reply pump. This catches the rest: conversations that
	// said something worth keeping and then went quiet. Hourly, because the
	// threads it looks for have been idle for six hours already.
	worker.Register(jobs.KindSweepMemories,
		memories.NewExtractionSweeper(memoryExtract.Conversations, queue, log).HandleSweep)

	// Reclaiming space, nothing more: a closed rate-limit window is never read
	// again. Daily rather than hourly because the rows are tiny and keeping a
	// day of them is what lets an operator explain a refusal after the fact.
	worker.Register(jobs.KindSweepOAuth,
		mcpauth.NewService(mcpauth.NewRepository(pool), nil, cfg.BaseURL).
			WithLogger(log).HandleSweep)
	worker.Register(jobs.KindSweepQuotas,
		quota.NewService(quota.NewRepository(pool), quota.Limits{}, nil).HandleSweep)
	worker.Register(jobs.KindSweepMessagingUpdates,
		messaging.NewUpdateSweeper(messaging.NewRepository(pool), log).HandleSweep)

	// The nudges this process raises are the ones the funnel needs to count,
	// so the worker reports to PostHog under the same rules as the web binary.
	posthogClient, posthogErr := analytics.NewClient(cfg.PostHog, cfg.Env.IsProduction())
	if posthogErr != nil {
		return posthogErr
	}
	defer func() { _ = posthogClient.Close() }()
	funnel := analytics.New(posthogClient)

	// Web Push. Without keys, Send delivers to nobody and reports zero.
	vapid := push.VAPIDFrom(cfg.Push)
	pushSvc := push.NewService(push.NewRepository(pool), push.NewSender(vapid), vapid, log)

	// APNs to the iOS app. Without a key it reaches nobody.
	apnsSvc, apnsErr := apns.FromConfig(apns.NewRepository(pool), cfg.APNs, log)
	if apnsErr != nil {
		return apnsErr
	}

	// Crew chat pushes each new message to the members who asked for it.
	// Only the push job runs here; the web owns sending and the live hub.
	crewChat := crews.NewChat(crews.NewRepository(pool), moderation.NewService(moderation.NewRepository(pool)), moderation.NewFilter(), queue).
		WithPushers(apnsSvc, pushSvc)
	worker.Register(jobs.KindCrewMessagePush, crewChat.HandlePushJob)

	// The weekly review's focus sets each week's training volume, and the
	// Sunday nudge asks for it.
	weeklySvc := weekly.NewService(weekly.NewRepository(pool), goalSvc, reportSvc).WithAchievements(achievementSvc).WithAwards(awardsSvc)

	// The coach's suggestion for each captured inbox item, on the fast model:
	// sorting one note does not need the strong one.
	inboxSvc := inbox.NewService(inbox.NewRepository(pool), inbox.Options{
		Suggester: inbox.NewAISuggester(runner, cfg.AI.FastModel), Goals: goalSvc, Users: userSvc, Log: log,
	})
	worker.Register(jobs.KindSuggestInbox, inboxSvc.HandleSuggestJob)
	reportSvc.WithFocus(weeklySvc)
	workoutSvc := workouts.NewService(workouts.Options{
		Repository: workouts.NewRepository(pool),
	}).WithActivity(activitySvc).WithVolume(weeklySvc)
	// Today's sets follow a lighter-day answer here too, so the nudges and
	// the lift recap read the session the person chose.
	//
	// Recovery is the one rule for a low morning, shared by the lighter-day
	// offer and the briefing below.
	healthReadings := health.NewService(health.NewRepository(pool))
	recoverySrc := insights.NewRecoverySource(healthReadings, stats.NewService(stats.Sources{
		Sleep: sleep.NewService(sleep.NewRepository(pool)), Health: healthReadings,
	}))
	lighterSvc := lighterday.NewService(lighterday.NewRepository(pool), recoverySrc, workoutSvc).WithAwards(awardsSvc)
	workoutSvc.WithLighter(lighterSvc)

	// Horizon's track record: each Monday the week's forecasts are stored, to
	// be scored against what happened once their day comes.
	horizonSvc := horizon.NewService(horizon.Options{
		Lifts:        lifts.NewService(lifts.NewRepository(pool), exercises.NewService(exercises.NewRepository(pool))),
		Plans:        workoutSvc,
		Measurements: biometricSvc,
		Readings:     healthReadings,
		Checks:       progresschecks.NewService(progresschecks.NewRepository(pool), mediaSvc, biometricSvc),
		Recovery:     horizon.NewMorningRecovery(recoverySrc),
		Targets:      preferences.NewService(preferences.NewRepository(pool)),
		Snapshots:    horizon.NewRepository(pool),
	})
	worker.Register(jobs.KindSweepHorizon, horizon.NewSweeper(userSvc, horizonSvc, log).HandleSweep)

	// The first week (internal/firstweek): days whose log turned up while the
	// person was not looking are recorded here, and weeks nobody closed are
	// ended. Runs whatever FIRST_WEEK_ENABLED says: the switch stops new weeks
	// starting, not running ones finishing.
	firstWeekSvc := firstweek.NewService(firstweek.Options{
		Repository: firstweek.NewRepository(pool),
		Goals:      goalSvc,
		Users:      userSvc,
		Proofs: logproofs.For(
			sleep.NewService(sleep.NewRepository(pool)), activitySvc,
			lifts.NewService(lifts.NewRepository(pool), exercises.NewService(exercises.NewRepository(pool))),
			meals.NewFoodLogService(mealsRepo), mind.NewService(mind.NewRepository(pool), checkinSvc), checkinSvc,
		),
		Funnel:  funnel,
		Enabled: cfg.FirstWeekEnabled,
		Log:     log,
	})

	nudgeSvc := nudges.NewService(nudges.NewRepository(pool), userSvc, checkinSvc, goalSvc).
		WithPrefs(notificationSvc).
		WithFanout(briefingNotify).
		WithPush(pushSvc).
		WithPush(apnsSvc).
		WithFunnel(funnel).
		WithWeek(nudges.WeekFrom{
			Chats:  memoryExtract.Conversations,
			Photos: mediaSvc,
			Facts:  memoryExtract.Memories,
		}).
		WithTraining(workoutSvc).
		WithSchedules(notificationSvc).
		WithMeals(nudges.MealsFrom{
			Reminders: meals.NewMealReminderService(mealsRepo),
			FoodLog:   meals.NewFoodLogService(mealsRepo),
		}).
		// The evening note that crewmates checked in and you have not.
		WithCrews(crews.NewService(crews.NewRepository(pool), crews.CheckInsFrom(checkinSvc), crews.WorkoutsFrom(activitySvc))).
		WithWeekly(weeklySvc).
		// 30 and 90 days after a decision: did it hold?
		WithDecisions(decisions.NewService(decisions.NewRepository(pool))).
		// Dose reminders the person scheduled; raised even in quiet hours.
		WithMedications(medications.NewService(medications.NewRepository(pool))).
		// The progress-check cadence the person chose.
		WithProgressChecks(progresschecks.NewService(progresschecks.NewRepository(pool), mediaSvc, biometricSvc)).
		// A running first week replaces the fixed first-week notes with its
		// evening note.
		WithFirstWeek(firstWeekNudges(firstWeekSvc))
	worker.Register(jobs.KindSweepNudges, nudges.NewSweeper(nudgeSvc, log).HandleSweep)

	// Strava imports and the coach's tools finish workouts and save check-ins
	// here too; without this they would leave "start today's session" standing
	// in the chat that only the web process could close.
	syncCoordinator := appsync.NewCoordinator(nudgeSvc)
	activitySvc.WithSync(syncCoordinator)
	checkinSvc.WithSync(syncCoordinator)

	mediaSvc.WithOnReady(func(ctx context.Context, userID, analysisID uuid.UUID) {
		_ = nudgeSvc.Note(ctx, userID, nudges.KindFormReady, analysisID.String(),
			"Your form check is ready",
			"I watched the clip. Open it to see the cues.",
			"/app/form/"+analysisID.String())
	})
	// The morning briefing also lands in the latest chat, captioned
	// "Briefing", and the bell note opens that thread.
	reportSvc.WithInbox(nudgeSvc).WithChats(memoryExtract.Conversations).
		WithToday(reports.NewTodayContext(
			recoverySrc,
			workoutSvc,
			// The briefing reads the calendar the same way the coach does:
			// through the person's own MCP calendar server, when connected.
			integrations.NewService(
				integrations.NewRepository(pool, sealer),
				integrations.NewCalendarAdapter(integrations.NewClient()),
			),
		))

	// Standing tasks: every fifteen minutes, each due watch runs through the
	// coach and what it says is posted into its thread, then raised as a
	// coach_reply on every channel (bell, Telegram, Web Push).
	standingCoach := coach.NewService(coach.Options{
		Registry:      registry,
		Conversations: memoryExtract.Conversations,
		// The record a watch reads, from the slices this process already
		// builds. Documents, media, health and integrations are left to the
		// web coach: a scheduled check is about what was logged, and
		// building those here would drag in their clients for no reader.
		ContextBuilder: coach.NewContextBuilder(memoryExtract.Conversations,
			goals.NewContextSource(goalSvc),
			checkins.NewContextSource(checkinSvc),
			memories.NewContextSource(memoryExtract.Memories),
			workouts.NewContextSource(workoutSvc),
			weekly.NewContextSource(weeklySvc),
			calculator.NewContextSource(calculatorSvc),
			activity.NewContextSource(activitySvc, stravaSvc),
			meals.NewContextSource(
				meals.NewTrackMealProgressService(meals.NewFoodLogService(mealsRepo), calculatorSvc),
				meals.NewDietPreferenceService(mealsRepo)),
			preferences.NewContextSource(preferences.NewService(preferences.NewRepository(pool))),
			mind.NewContextSource(mind.NewService(mind.NewRepository(pool), checkinSvc)),
			hydration.NewContextSource(hydration.NewService(hydration.NewRepository(pool))),
			sleep.NewContextSource(sleep.NewService(sleep.NewRepository(pool))),
			caffeine.NewContextSource(caffeine.NewService(caffeine.NewRepository(pool))),
			lifts.NewContextSource(lifts.NewService(lifts.NewRepository(pool), exercises.NewService(exercises.NewRepository(pool))).WithRecaps(activitySvc, workoutSvc)),
			fasting.NewContextSource(fasting.NewService(fasting.NewRepository(pool))),
			supplements.NewContextSource(supplements.NewService(supplements.NewRepository(pool))),
			medications.NewContextSource(medications.NewService(medications.NewRepository(pool))),
			screentime.NewContextSource(screentime.NewService(screentime.NewRepository(pool))),
			soreness.NewContextSource(soreness.NewService(soreness.NewRepository(pool))),
			milestones.NewContextSource(milestones.NewService(milestones.NewRepository(pool))),
			habits.NewContextSource(habits.NewService(habits.NewRepository(pool))),
			reports.NewContextSource(reportSvc),
		).WithMetrics(metricsReg),
		PromptBuilder: coach.NewPromptBuilder(),
		Chains:        cfg.AI.ChainSet(),
		Model:         cfg.AI.Model,
		FastModel:     cfg.AI.FastModel,
	})
	watchSvc := watches.NewService(watches.NewRepository(pool), userSvc)
	worker.Register(jobs.KindSweepWatches,
		watches.NewSweeper(watchSvc, standingCoach, nudgeSvc, log).HandleSweep)

	// The coach speaking first: hourly, at most once a day per person, on a
	// low-recovery morning (it lightens the session, with an undo) or the
	// morning after a missed session (it offers to move it). Same coach and
	// context as a standing task. See internal/outreach.
	outreachOpts := outreach.Options{
		Repository: outreach.NewRepository(pool),
		Prefs:      notificationSvc,
		Lighter:    lighterSvc,
		Training:   workoutSvc,
		FirstWeek:  firstWeekSvc,
		Writer:     standingCoach,
		Chats:      memoryExtract.Conversations,
		Notifier:   nudgeSvc,
		Users:      userSvc,
		Log:        log,
	}
	if messagingSvc != nil {
		// Only when Telegram is configured: a nil *messaging.Service in the
		// interface would not compare equal to nil.
		outreachOpts.Chat = messagingSvc
	}
	worker.Register(jobs.KindSweepOutreach, outreach.NewSweeper(outreach.NewService(outreachOpts)).HandleSweep)

	// The first week's own sweep: logged days noticed, unclosed weeks ended.
	worker.Register(jobs.KindSweepFirstWeek, firstweek.NewSweeper(firstWeekSvc).HandleSweep)

	// The daily post: one short read for everyone, written and reviewed by
	// the cheap model once a UTC day. See internal/dailyposts.
	dailyPostWriter := dailyposts.NewWriter(dailyposts.NewRepository(pool), reports.ClientFromChain(runner), cfg.AI.FastModel, log)
	worker.Register(jobs.KindDailyPost, dailyPostWriter.HandleSweep)

	// Compaction of long threads. The coach enqueues this from the reply pump
	// once a conversation outgrows the context window; the sweep catches the
	// ones it never saw — threads continued from Telegram or MCP, and enqueues
	// lost to a restart.
	summarizer := conversations.NewSummarizer(conversations.SummarizerOptions{
		Conversations: memoryExtract.Conversations,
		Client:        conversations.ClientFromChain(runner),
		Model:         cfg.AI.FastModel,
		Log:           log,
	})
	worker.Register(jobs.KindSummarizeConversation, summarizer.HandleSummarizeJob)
	worker.Register(jobs.KindSweepSummaries,
		conversations.NewSummarySweeper(memoryExtract.Conversations, queue, 0, log).HandleSweep)

	worker.RegisterPeriodic(15*time.Minute, jobs.KindSweepEmbeddings, struct{}{})
	worker.RegisterPeriodic(time.Hour, jobs.KindSweepMemories, struct{}{})
	worker.RegisterPeriodic(time.Hour, jobs.KindSweepNudges, struct{}{})
	worker.RegisterPeriodic(time.Hour, jobs.KindSweepOutreach, struct{}{})
	worker.RegisterPeriodic(time.Hour, jobs.KindSweepFirstWeek, struct{}{})
	worker.RegisterPeriodic(time.Hour, jobs.KindDailyPost, struct{}{})
	worker.RegisterPeriodic(time.Hour, jobs.KindSweepReports, struct{}{})
	worker.RegisterPeriodic(time.Hour, jobs.KindSweepBriefings, struct{}{})
	worker.RegisterPeriodic(15*time.Minute, jobs.KindSweepWatches, struct{}{})
	worker.RegisterPeriodic(time.Hour, jobs.KindSweepDigests, struct{}{})
	worker.RegisterPeriodic(time.Hour, jobs.KindSweepAreaStreaks, struct{}{})
	worker.RegisterPeriodic(time.Hour, jobs.KindSweepCrewChallenges, struct{}{})
	worker.RegisterPeriodic(time.Hour, jobs.KindSweepBadges, struct{}{})
	worker.RegisterPeriodic(time.Hour, jobs.KindSweepHorizon, struct{}{})
	worker.RegisterPeriodic(24*time.Hour, jobs.KindSweepRarity, struct{}{})
	worker.RegisterPeriodic(time.Hour, jobs.KindSweepSummaries, struct{}{})
	worker.RegisterPeriodic(time.Hour, jobs.KindSweepStrava, struct{}{})
	worker.RegisterPeriodic(24*time.Hour, jobs.KindSweepQuotas, struct{}{})
	worker.RegisterPeriodic(24*time.Hour, jobs.KindSweepMessagingUpdates, struct{}{})

	// Daily. Nothing here is urgent — the rows it removes are already expired
	// and unusable — and one replica runs this, so a shorter interval would
	// buy nothing but writes.
	worker.RegisterPeriodic(24*time.Hour, jobs.KindSweepOAuth, struct{}{})

	// Breaking-news ticker: one idempotent upsert from the shared feed
	// aggregator every five minutes. Skipped entirely without FEEDS_BASE_URL.
	if cfg.News.Enabled() {
		newsSvc := news.NewService(
			news.NewRepository(pool),
			news.NewClient(cfg.News.FeedsBaseURL, nil),
			preferences.NewService(preferences.NewRepository(pool)),
			cfg.News.CuratedFeeds,
		)
		worker.Register(jobs.KindSweepNewsTicker, news.NewSweeper(newsSvc, log).HandleSweep)
		worker.RegisterPeriodic(5*time.Minute, jobs.KindSweepNewsTicker, struct{}{})
	}

	// The web release applies the migrations, and in the cluster this process
	// is a release of its own that can start first. Taking a job before then
	// would run new code against the old schema. The probes answer meanwhile.
	if !cfg.AutoMigrate {
		if waitErr := database.WaitForMigrations(ctx, cfg.DatabaseURL, migrationWait, log); waitErr != nil {
			if ctx.Err() != nil {
				return nil
			}
			return waitErr
		}
	}

	log.Info("worker ready",
		slog.String("ai_provider", registry.DefaultName()),
		slog.String("bucket", cfg.Storage.Bucket),
		slog.Bool("embeddings", documentEmbedder.Enabled()),
		lifecycle.CPU(),
	)

	return worker.Run(ctx)
}

// syncStravaHandler adapts the service to the worker's Handler signature.
// The payload type lives in jobs so neither side has to import the other.
func syncStravaHandler(svc *strava.Service) jobs.Handler {
	return func(ctx context.Context, raw json.RawMessage) error {
		var payload jobs.SyncStravaPayload
		if err := json.Unmarshal(raw, &payload); err != nil {
			return err
		}
		return svc.HandleSyncJob(ctx, payload.UserID)
	}
}

func newLogger(cfg *config.Config) *slog.Logger {
	opts := &slog.HandlerOptions{Level: parseLevel(cfg.LogLevel)}

	if cfg.Env.IsProduction() {
		return slog.New(slog.NewJSONHandler(os.Stdout, opts)).With(slog.String("service", "worker"))
	}
	return slog.New(slog.NewTextHandler(os.Stdout, opts)).With(slog.String("service", "worker"))
}

func parseLevel(s string) slog.Level {
	switch strings.ToLower(strings.TrimSpace(s)) {
	case "debug":
		return slog.LevelDebug
	case "warn", "warning":
		return slog.LevelWarn
	case "error":
		return slog.LevelError
	default:
		return slog.LevelInfo
	}
}

// firstWeekNudges is the running first week as the nudge sweep reads it:
// days 1 to 7 of an active week, nothing otherwise.
func firstWeekNudges(svc *firstweek.Service) nudges.FirstWeekFunc {
	return func(ctx context.Context, user users.User) (nudges.FirstWeekDay, bool, error) {
		t, ok, err := svc.Today(ctx, user)
		if err != nil || !ok || t.Programme.Status != firstweek.StatusActive || !firstweek.InWeek(t.Day) {
			return nudges.FirstWeekDay{}, false, err
		}
		return nudges.FirstWeekDay{Day: t.Day, Template: t.Programme.Template, Done: t.Done}, true, nil
	}
}
