package cmd

import (
	"net/http"
	"os"

	"github.com/impactscope-organization/wobsongo/external"
	"github.com/impactscope-organization/wobsongo/internal"
	"github.com/impactscope-organization/wobsongo/internal/data"
	"github.com/impactscope-organization/wobsongo/internal/db"
	"github.com/impactscope-organization/wobsongo/internal/queue"
	"github.com/impactscope-organization/wobsongo/internal/repo"
	"github.com/impactscope-organization/wobsongo/internal/service"
	"github.com/impactscope-organization/wobsongo/internal/worker"
	"github.com/jackc/pgx/v5"
	"github.com/riverqueue/river"
	"github.com/riverqueue/river/riverdriver/riverpgxv5"
	"github.com/spf13/cobra"
)

var serveCmd = &cobra.Command{
	Use:   "serve",
	Short: "Run the HTTP API server",
	Run: func(cmd *cobra.Command, _ []string) {
		config := internal.NewConfig(EnvFile)
		if err := config.IsOK(); err != nil {
			cmd.PrintErrf("Config error: %s\n", err.Error())
			os.Exit(1)
			return
		}

		// Initialize database connection pool. Uses repo.NewPgxPool (not
		// pgxpool.New) so pgvector types are registered on every connection —
		// required for document_chunks.embedding to (de)serialize correctly.
		pool, err := repo.NewPgxPool(cmd.Context(), config.PostgresURI)
		if err != nil {
			cmd.PrintErrf("Failed to connect to database: %s\n", err.Error())
			os.Exit(1)
			return
		}
		defer pool.Close()

		apifyDispatcher := external.NewDispatcher(
			config.ApifyConfig.Token,
			config.ApifyConfig.TikTokActorID,
			config.ApifyConfig.IGActorID,
			config.ApifyConfig.FBActorID,
		)

		botClient := external.NewBotClient(
			config.BotBaseURL,
			config.BotCallbackPSK,
			config.BotExtractPSK,
		)

		// The media provider is constructed here (not inside buildApp) so it
		// can be shared with River workers, which must be registered before
		// the river.Client (and therefore before buildApp) exists.
		if err := internal.IsS3OK(config.S3Config); err != nil {
			cmd.PrintErrf("Config error: %s\n", err.Error())
			os.Exit(1)
			return
		}
		mediaProvider, err := repo.NewS3Provider(cmd.Context(), config.S3Config)
		if err != nil {
			cmd.PrintErrf("Failed to initialize S3 media provider: %s\n", err.Error())
			os.Exit(1)
			return
		}
		mediaService := service.NewMediaService(mediaProvider)
		doclingClient := external.NewDoclingClient(config.DoclingBaseURL)

		if err := internal.IsVLMOK(config.VLMConfig); err != nil {
			cmd.PrintErrf("Config error: %s\n", err.Error())
			os.Exit(1)
			return
		}
		vlmClient := external.NewVLMClient(
			config.VLMConfig.BaseURL,
			config.VLMConfig.Model,
			config.VLMConfig.APIKey,
		)

		if err := internal.IsEmbeddingOK(config.EmbeddingConfig); err != nil {
			cmd.PrintErrf("Config error: %s\n", err.Error())
			os.Exit(1)
			return
		}
		embeddingClient := newEmbeddingClient(config.EmbeddingConfig)

		if err := internal.IsExtractionOK(config.ExtractionConfig); err != nil {
			cmd.PrintErrf("Config error: %s\n", err.Error())
			os.Exit(1)
			return
		}
		extractionClient := external.NewExtractionClient(
			config.ExtractionConfig.BaseURL,
			config.ExtractionConfig.Model,
			config.ExtractionConfig.APIKey,
		)

		if err := internal.IsTranslationOK(config.TranslationConfig); err != nil {
			cmd.PrintErrf("Config error: %s\n", err.Error())
			os.Exit(1)
			return
		}
		translationClient := external.NewTranslationClient(
			config.TranslationConfig.BaseURL,
			config.TranslationConfig.Model,
			config.TranslationConfig.APIKey,
		)

		if err := internal.IsClaimCheckOK(config.ClaimCheckConfig); err != nil {
			cmd.PrintErrf("Config error: %s\n", err.Error())
			os.Exit(1)
			return
		}
		claimAnalyzerClient := external.NewClaimAnalyzerClient(
			config.ClaimCheckConfig.BaseURL,
			config.ClaimCheckConfig.Model,
			config.ClaimCheckConfig.APIKey,
		)
		judgeClient := external.NewJudgeClient(
			config.ClaimCheckConfig.BaseURL,
			config.ClaimCheckConfig.Model,
			config.ClaimCheckConfig.APIKey,
		)

		// riverClient is assigned below, after workers (which need to be
		// registered via river.AddWorker before river.NewClient produces the
		// client) are constructed. ChunkRepo/RiverJobEnqueuer only resolve it
		// lazily, at Enqueue-call time — always well after riverClient.Start()
		// — so this ordering is safe. See their constructors' doc comments.
		var riverClient *river.Client[pgx.Tx]
		riverClientFn := func() *river.Client[pgx.Tx] { return riverClient }

		chunkRepo := repo.NewDocumentChunkRepo(db.New(pool), pool, riverClientFn)
		jobEnqueuer := repo.NewRiverJobEnqueuer(pool, riverClientFn)

		// Same reasoning as chunkRepo's nil case used to be: this document
		// repo instance is only used by the worker to backfill PageCount/Title
		// after parsing (GetByID+Update) — it never calls Enqueue. The
		// HTTP-facing document repo (with a real riverClient) is built
		// separately, inside buildApp.
		workerDocumentRepo := repo.NewDocumentRepo(db.New(pool), pool, nil)
		documentService := service.NewDocumentService(workerDocumentRepo)

		atomicKnowledgeRepo := repo.NewAtomicKnowledgeRepo(db.New(pool), pool)

		workerVideoRepo := repo.NewVideoRepo(db.New(pool), pool, riverClientFn)
		workerVideoService := service.NewVideoService(workerVideoRepo)
		agentApifyRepo := repo.NewApifyRepo(riverClientFn)
		agentVideoRepo := repo.NewVideoRepo(db.New(pool), pool, riverClientFn)
		agentVideoService := service.NewVideoService(agentVideoRepo)
		workerConversationRepo := repo.NewConversationRepo(db.New(pool), pool, riverClientFn)
		workerConversationService := service.NewConversationService(workerConversationRepo)
		workerBotSettingsService := service.NewBotSettingsService(
			repo.NewBotSettingsRepo(db.New(pool), pool),
		).WithDefaults(config.BotDefaultsConfig.Tone, config.BotDefaultsConfig.Length)
		// register workers with River
		workers := river.NewWorkers()

		// register ExtractMediaWorker with River
		mediaWorker := worker.NewExtractMediaWorker(apifyDispatcher, botClient)
		river.AddWorker(workers, mediaWorker)

		// One ASR client shared by the video and voice-message workers.
		asrClient := external.NewASRClient(
			config.ASRConfig.Endpoint,
			config.ASRConfig.Model,
			config.ASRConfig.SourceLang,
		)

		transcriptionWorker := worker.NewTranscriptionWorker(
			workerVideoService,
			asrClient,
			botClient,
			workerConversationService,
		)
		river.AddWorker(workers, transcriptionWorker)

		// The voice worker downloads the media itself (the bot only forwards a
		// reference), parks it in S3 and lets the ASR service fetch it by
		// presigned URL. There is deliberately no mock fallback here.
		voiceMediaClient := external.NewVoiceMediaClient(
			config.VoiceMediaConfig.TwilioAccountSID,
			config.VoiceMediaConfig.TwilioAuthToken,
			config.VoiceMediaConfig.TelegramBotToken,
		)
		voiceWorker := worker.NewVoiceTranscriptionWorker(
			voiceMediaClient,
			mediaProvider,
			mediaService,
			asrClient,
			workerConversationService,
			botClient,
		)
		river.AddWorker(workers, voiceWorker)

		// register ParseDocumentWorker with River
		parseDocumentWorker := worker.NewParseDocumentWorker(
			doclingClient,
			mediaService,
			mediaProvider,
			jobEnqueuer,
		)
		river.AddWorker(workers, parseDocumentWorker)

		// register ProcessParsedDocumentWorker with River
		processParsedDocumentWorker := worker.NewProcessParsedDocumentWorker(
			mediaProvider,
			documentService,
			chunkRepo,
		)
		river.AddWorker(workers, processParsedDocumentWorker)

		// register CaptionImageChunksWorker with River
		captionImageChunksWorker := worker.NewCaptionImageChunksWorker(
			mediaProvider,
			chunkRepo,
			documentService,
			vlmClient,
		)
		river.AddWorker(workers, captionImageChunksWorker)

		// register EmbedChunksWorker with River
		embedChunksWorker := worker.NewEmbedChunksWorker(chunkRepo, embeddingClient)
		river.AddWorker(workers, embedChunksWorker)

		// register ExtractKnowledgeWorker with River
		extractKnowledgeWorker := worker.NewExtractKnowledgeWorker(
			chunkRepo,
			atomicKnowledgeRepo,
			documentService,
			extractionClient,
			config.ExtractionConfig.Concurrency,
		)
		river.AddWorker(workers, extractKnowledgeWorker)

		// register EmbedKnowledgeWorker with River
		embedKnowledgeWorker := worker.NewEmbedKnowledgeWorker(atomicKnowledgeRepo, embeddingClient)
		river.AddWorker(workers, embedKnowledgeWorker)

		// register TranslateChunksWorker with River
		translateChunksWorker := worker.NewTranslateChunksWorker(
			chunkRepo,
			documentService,
			translationClient,
			config.TranslationConfig.Concurrency,
		)
		river.AddWorker(workers, translateChunksWorker)

		workerRAGService := service.NewRAGService(chunkRepo, atomicKnowledgeRepo, embeddingClient)
		narrativeRepo := repo.NewNarrativeRepo(db.New(pool), pool, riverClientFn)
		narrativeStatementClient := external.NewNarrativeStatementClient(
			config.ClaimCheckConfig.BaseURL,
			config.ClaimCheckConfig.Model,
			config.ClaimCheckConfig.APIKey,
		)
		narrativeService := service.NewNarrativeService(
			narrativeRepo,
			embeddingClient,
			narrativeStatementClient,
			config.NarrativeConfig.MatchThreshold,
		)
		workerClaimService := service.NewClaimService(
			claimAnalyzerClient,
			judgeClient,
			workerRAGService,
		).WithNarratives(narrativeService)
		claimCheckWorker := worker.NewClaimCheckWorker(
			workerClaimService,
			botClient,
			workerConversationService,
		)
		river.AddWorker(workers, claimCheckWorker)

		agentApifyService := service.NewApifyService(
			agentApifyRepo,
			agentVideoRepo,
			agentVideoService,
			http.DefaultClient,
			botClient,
			config.ApifyConfig.Token,
			config.APISchemes()[0]+"://"+config.APIHost,
		)

		agentLLMConfig, err := internal.NewAgentLLMConfig()
		if err != nil {
			cmd.PrintErrf("Config error: %s\n", err.Error())
			os.Exit(1)
			return
		}
		agentService, err := service.NewAgentService(
			workerConversationRepo,
			agentApifyService,
			workerClaimService,
			workerBotSettingsService,
			botClient,
			agentLLMConfig.Enabled,
			agentLLMConfig.Provider,
			agentLLMConfig.Model,
			agentLLMConfig.BaseURL,
			agentLLMConfig.APIKey,
		)
		if err != nil {
			cmd.PrintErrf("Config error: %s\n", err.Error())
			os.Exit(1)
			return
		}
		agentTurnWorker := worker.NewAgentTurnWorker(agentService, botClient)
		river.AddWorker(workers, agentTurnWorker)

		workerSpeechService := service.NewSpeechService(
			translationClient,
			newSpeechSynthesizer(config),
			repo.NewSpeechRepo(riverClientFn, config.TTSConfig.MaxPendingJobs),
		)
		speechWorker := worker.NewSpeechWorker(
			workerSpeechService,
			botClient,
			mediaProvider,
			mediaService,
		)
		river.AddWorker(workers, speechWorker)

		river.AddWorker(workers, worker.NewClusterClaimWorker(narrativeService))
		river.AddWorker(workers, worker.NewDeactivateNarrativesWorker(
			narrativeService,
			config.NarrativeConfig.ActiveWindow,
		))

		river.AddWorker(workers, worker.NewTTSAudioCleanupWorker(mediaProvider))

		// The crawl jobs need the Apify TikTok actor; without it they are
		// neither registered nor scheduled.
		crawlEnabled := config.ApifyConfig.Token != "" &&
			config.ApifyConfig.TikTokActorID != ""
		var (
			crawlService   *service.CrawlService
			crawlScheduler *worker.CrawlScheduler
		)
		if crawlEnabled {
			videoRepo := repo.NewVideoRepo(db.New(pool), pool, riverClientFn)
			tikTokScraper := external.NewTikTokScraperClient(
				config.ApifyConfig.Token,
				config.ApifyConfig.TikTokActorID,
			)
			crawlService = service.NewCrawlService(
				repo.NewCrawlerRepo(db.New(pool), pool),
				repo.NewInfluencerRepo(db.New(pool), pool),
				videoRepo,
				tikTokScraper,
			)
			river.AddWorker(workers, worker.NewDiscoverVideosWorker(crawlService))
			river.AddWorker(workers, worker.NewMonitorCreatorWorker(crawlService))
			screenService := service.NewScreenService(videoRepo, claimAnalyzerClient)
			river.AddWorker(workers, worker.NewScreenMultipleVideoWorker(screenService))
			river.AddWorker(workers, worker.NewScreenSingleVideoWorker(screenService))
			crawlScheduler = worker.NewCrawlScheduler(riverClientFn)
			transcribeService := service.NewTranscribeService(videoRepo, tikTokScraper, asrClient)
			river.AddWorker(
				workers,
				worker.NewTranscribeSingleDiscoveredVideoWorker(transcribeService),
			)
			analyzeService := service.NewAnalyzeService(videoRepo, workerClaimService)
			river.AddWorker(workers, worker.NewAnalyzeSingleVideoWorker(analyzeService))
			river.AddWorker(
				workers,
				worker.NewTranscribeMultipleDiscoveredVideoWorker(transcribeService),
			)
			river.AddWorker(workers, worker.NewAnalyzeMultipleVideoWorker(analyzeService))
		}

		// Scheduled periodic jobs by River.
		periodicJobs := []*river.PeriodicJob{
			river.NewPeriodicJob(
				river.PeriodicInterval(queue.TTSAudioCleanupInterval),
				func() (river.JobArgs, *river.InsertOpts) {
					return queue.TTSAudioCleanupJob{}, nil
				},
				&river.PeriodicJobOpts{RunOnStart: true},
			),
			river.NewPeriodicJob(
				river.PeriodicInterval(queue.NarrativeDeactivateInterval),
				func() (river.JobArgs, *river.InsertOpts) {
					return queue.DeactivateNarrativesJob{}, nil
				},
				&river.PeriodicJobOpts{RunOnStart: true},
			),
		}
		if crawlEnabled {
			periodicJobs = append(periodicJobs,
				river.NewPeriodicJob(
					river.PeriodicInterval(queue.MonitorCheckInterval),
					func() (river.JobArgs, *river.InsertOpts) {
						return queue.MonitorCreatorJob{Trigger: queue.CrawlTriggerScheduled}, nil
					},
					&river.PeriodicJobOpts{RunOnStart: true},
				),
				river.NewPeriodicJob(
					river.PeriodicInterval(queue.ScreenCheckInterval),
					func() (river.JobArgs, *river.InsertOpts) {
						return queue.ScreenMultipleVideoJob{}, nil
					},
					&river.PeriodicJobOpts{RunOnStart: true},
				),
				river.NewPeriodicJob(
					river.PeriodicInterval(queue.TranscribeCheckInterval),
					func() (river.JobArgs, *river.InsertOpts) {
						return queue.TranscribeMultipleDiscoveredVideoJob{}, nil
					},
					&river.PeriodicJobOpts{RunOnStart: true},
				),
				river.NewPeriodicJob(
					river.PeriodicInterval(queue.AnalyzeCheckInterval),
					func() (river.JobArgs, *river.InsertOpts) {
						return queue.AnalyzeMultipleVideoJob{}, nil
					},
					&river.PeriodicJobOpts{RunOnStart: true},
				),
			)
		}

		// Initialize River client with the database pool and registered workers.
		// Document ingestion, media (video) processing, voice transcription,
		// speech synthesis and maintenance each get their own queue (see each
		// job DTO's InsertOpts() in internal/queue)  so a long-running
		// document import — extraction alone can run for hours on a large
		// document, see internal/worker/extract_knowledge.go — can't starve
		// video processing of worker slots, or vice versa.
		riverClient, err = river.NewClient(riverpgxv5.New(pool), &river.Config{
			Queues: map[string]river.QueueConfig{
				queue.QueueDocumentIngestion: {MaxWorkers: 10},
				queue.QueueMediaProcessing:   {MaxWorkers: 10},
				queue.QueueVoiceTranscription: {
					MaxWorkers: queue.DefaultVoiceTranscriptionMaxWorkers,
				},
				queue.QueueSpeechSynthesis: {MaxWorkers: config.TTSConfig.MaxWorkers},
				queue.QueueMaintenance:     {MaxWorkers: queue.MaintenanceMaxWorkers},
				queue.QueueNarrativeClustering: {
					MaxWorkers: queue.DefaultNarrativeClusteringMaxWorkers,
				},
				queue.QueueCrawler:            {MaxWorkers: queue.CrawlerMaxWorkers},
				queue.QueueScreening:          {MaxWorkers: config.ScreenConfig.MaxConcurrency},
				queue.QueueScreenDispatch:     {MaxWorkers: queue.ScreenDispatchMaxWorkers},
				queue.QueueClaimBackfill:      {MaxWorkers: queue.DefaultClaimBackfillMaxWorkers},
				queue.QueueTranscription:      {MaxWorkers: config.TranscribeConfig.MaxConcurrency},
				queue.QueueAnalysis:           {MaxWorkers: config.AnalyzeConfig.MaxConcurrency},
				queue.QueueTranscribeDispatch: {MaxWorkers: queue.TranscribeDispatchMaxWorkers},
				queue.QueueAnalyzeDispatch:    {MaxWorkers: queue.AnalyzeDispatchMaxWorkers},
			},
			Workers:      workers,
			PeriodicJobs: periodicJobs,
		})
		if err != nil {
			cmd.PrintErrf("Failed to initialize job queue: %s\n", err.Error())
			os.Exit(1)
			return
		}

		if err := riverClient.Start(cmd.Context()); err != nil {
			cmd.PrintErrf("Failed to start job queue: %s\n", err.Error())
			os.Exit(1)
			return
		}
		if crawlScheduler != nil {
			intervalHours, err := crawlService.DiscoveryIntervalHours(cmd.Context())
			if err != nil {
				cmd.PrintErrf("Failed to load discovery interval: %s\n", err.Error())
				os.Exit(1)
				return
			}
			crawlScheduler.Reschedule(intervalHours, true)
		}
		defer func() {
			if err := riverClient.Stop(cmd.Context()); err != nil {
				cmd.PrintErrf("Failed to stop River client: %v", err)
				os.Exit(1)
				return
			}
		}()

		var discoveryRescheduler data.DiscoveryRescheduler
		if crawlScheduler != nil {
			discoveryRescheduler = crawlScheduler
		}

		// Build and start HTTP API server.
		app := buildApp(config, pool, riverClient, mediaProvider, buildAppClaimCheckDeps{
			chunkRepo:           chunkRepo,
			knowledgeRepo:       atomicKnowledgeRepo,
			embedder:            embeddingClient,
			claimAnalyzer:       claimAnalyzerClient,
			claimJudge:          judgeClient,
			narrativeRepo:       narrativeRepo,
			narrativeStatements: narrativeStatementClient,
		}, buildAppSpeechDeps{
			translator:  translationClient,
			synthesizer: newSpeechSynthesizer(config),
		}, discoveryRescheduler)

		cmd.Printf("Starting the server at %s\n", config.APIHost)
		if err := app.Start(); err != nil {
			cmd.PrintErrf("cannot start the server: %s", err.Error())
			os.Exit(1)
			return
		}
	},
}

// newEmbeddingClient constructs the data.Embedder implementation matching
// cfg.Provider — shared between cmd/server.go and cmd/healthcheck.go so both
// exercise the exact same wire shape. Assumes internal.IsEmbeddingOK(cfg)
// has already been checked (Provider is guaranteed recognized by that gate).
func newEmbeddingClient(cfg *internal.EmbeddingConfig) data.Embedder {
	if cfg.Provider == internal.EmbeddingProviderModalBGE {
		return external.NewModalBGEClient(cfg.BaseURL, cfg.APIKey)
	}
	return external.NewEmbeddingClient(cfg.BaseURL, cfg.Model, cfg.APIKey)
}

// newSpeechSynthesizer returns the TTS client for the configured endpoint
func newSpeechSynthesizer(config *internal.Config) data.SpeechSynthesizer {
	tts := config.TTSConfig.ModalMeloTTSConfig
	if tts.UseMock() {
		config.Logger.Warn(
			"MODAL_TTS_ENDPOINT selects the mock TTS client, voice replies will not be playable audio",
		)
		return external.NewMockTTSClient()
	}
	return external.NewTTSClient(tts.Endpoint)
}
