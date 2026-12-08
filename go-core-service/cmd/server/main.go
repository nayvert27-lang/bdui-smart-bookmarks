package main

import (
	"context"
	"flag"
	"log"
	"net/http"
	"os"
	"os/signal"
	"syscall"
	"time"

	"bdui-core/internal/api"
	"bdui-core/internal/bdui"
	"bdui-core/internal/bot"
	"bdui-core/internal/config"
	"bdui-core/internal/enrich"
	"bdui-core/internal/seed"
	"bdui-core/internal/service"
	"bdui-core/internal/store"
)

func main() {
	seedOnly := flag.Bool("seed-only", false, "seed default BDUI screens into MongoDB and exit")
	flag.Parse()
	cfg := config.Load()
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	mongo, err := connectMongo(ctx, cfg)
	if err != nil {
		log.Fatalf("mongo: %v", err)
	}
	defer mongo.Close(context.Background())
	if err := seed.Screens(ctx, mongo); err != nil {
		log.Fatalf("seed: %v", err)
	}
	if *seedOnly {
		log.Println("seed complete")
		return
	}

	pg, err := retry(ctx, "postgres", func() (*store.Postgres, error) { return store.NewPostgres(ctx, cfg.DatabaseURL) })
	if err != nil {
		log.Fatalf("postgres: %v", err)
	}
	defer pg.Close()

	svc := &service.Service{Data: pg, Enricher: enrich.NewClient(cfg.EnrichURL)}
	srv := &api.Server{Renderer: bdui.New(mongo, pg), Svc: svc}
	httpSrv := &http.Server{Addr: ":" + cfg.Port, Handler: srv.Engine(), ReadHeaderTimeout: 5 * time.Second}

	if cfg.BotToken != "" {
		core := bot.NewCore(bot.NewHTTPClient(cfg.BDUIAPIURL), svc)
		go func() {
			if err := bot.Run(ctx, cfg.BotToken, core); err != nil {
				log.Printf("telegram bot stopped: %v", err)
			}
		}()
	} else {
		log.Println("TELEGRAM_BOT_TOKEN not set: running REST API only")
	}

	go func() {
		<-ctx.Done()
		shutdown, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		_ = httpSrv.Shutdown(shutdown)
	}()
	log.Printf("BDUI core listening on :%s", cfg.Port)
	if err := httpSrv.ListenAndServe(); err != nil && err != http.ErrServerClosed {
		log.Fatal(err)
	}
}

func connectMongo(ctx context.Context, cfg config.Config) (*store.Mongo, error) {
	return retry(ctx, "mongo", func() (*store.Mongo, error) { return store.NewMongo(ctx, cfg.MongoURI, cfg.MongoDB) })
}

// retry позволяет сервису стартовать, пока базы данных ещё не полностью готовы.
func retry[T any](ctx context.Context, what string, f func() (T, error)) (T, error) {
	var zero T
	var err error
	for i := 0; i < 20; i++ {
		var v T
		if v, err = f(); err == nil {
			return v, nil
		}
		log.Printf("waiting for %s: %v", what, err)
		select {
		case <-ctx.Done():
			return zero, ctx.Err()
		case <-time.After(2 * time.Second):
		}
	}
	return zero, err
}
