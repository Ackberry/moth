package main

import (
	"context"
	"flag"
	"fmt"
	"log"
	"net/http"
	"os"
	"strings"
	"time"

	_ "time/tzdata"

	"github.com/Ackberry/moth/internal/ai"
	"github.com/Ackberry/moth/internal/config"
	"github.com/Ackberry/moth/internal/engine"
	"github.com/Ackberry/moth/internal/mail"
	"github.com/Ackberry/moth/internal/routing"
	"github.com/Ackberry/moth/internal/store"
	"github.com/Ackberry/moth/internal/web"
)

func main() {
	log.SetFlags(log.LstdFlags)
	cfg, err := config.Load(".env")
	if err != nil {
		log.Fatal(err)
	}
	cmd := "serve"
	args := os.Args[1:]
	if len(args) > 0 && !strings.HasPrefix(args[0], "-") {
		cmd, args = args[0], args[1:]
	}
	switch cmd {
	case "serve":
		if err := serve(cfg); err != nil {
			log.Fatal(err)
		}
	case "seed":
		if err := seed(cfg); err != nil {
			log.Fatal(err)
		}
	case "demo-mail":
		if err := demoMail(cfg, args); err != nil {
			log.Fatal(err)
		}
	default:
		fmt.Fprintf(os.Stderr, "usage: moth [serve|seed|demo-mail -case ID]\n")
		os.Exit(2)
	}
}

func serve(cfg config.Config) error {
	eng, err := newEngine(cfg)
	if err != nil {
		return err
	}
	s := &web.Server{
		Engine:        eng,
		Demo:          cfg.Demo,
		Mocks:         cfg.Mock,
		Inbox:         cfg.InboxEmail,
		Verify:        cfg.VerifyWebhook,
		WebhookSecret: cfg.WebhookSecret,
		TickSecret:    cfg.TickSecret,
	}
	h, err := s.Handler()
	if err != nil {
		return err
	}
	if cfg.TickSecret == "" {
		log.Printf("warning: MOTH_TICK_SECRET is empty, so POST /tick is open")
	}
	if cfg.Demo {
		log.Printf("demo controls are on (MOTH_DEMO=true)")
	}
	log.Printf("listening on %s mock=%v data=%s", cfg.Addr, cfg.Mock, cfg.DataDir)
	srv := &http.Server{
		Addr:              cfg.Addr,
		Handler:           h,
		ReadHeaderTimeout: 10 * time.Second,
	}
	return srv.ListenAndServe()
}

func seed(cfg config.Config) error {
	eng, err := newEngine(cfg)
	if err != nil {
		return err
	}
	notes, err := eng.Seed(context.Background())
	if err != nil {
		return err
	}
	for _, n := range notes {
		fmt.Println(n)
	}
	return nil
}

func demoMail(cfg config.Config, args []string) error {
	fs := flag.NewFlagSet("demo-mail", flag.ContinueOnError)
	id := fs.String("case", "", "case id")
	if err := fs.Parse(args); err != nil {
		return err
	}
	if *id == "" {
		return fmt.Errorf("demo-mail needs -case")
	}
	eng, err := newEngine(cfg)
	if err != nil {
		return err
	}
	got, err := eng.SimulateClosed(context.Background(), *id)
	if err != nil {
		return err
	}
	if got == "" {
		return fmt.Errorf("the closed email did not match case %s", *id)
	}
	fmt.Println("moved", got, "to awaiting re-photo")
	return nil
}

func newEngine(cfg config.Config) (*engine.Engine, error) {
	st, err := store.Open(cfg.DataDir)
	if err != nil {
		return nil, err
	}
	var decider ai.Decider
	var drafter ai.Drafter
	if cfg.Mock {
		decider = ai.Mock{}
		drafter = ai.Mock{}
	} else {
		if cfg.JevBase != "" {
			decider = &ai.Jev{Base: cfg.JevBase, Key: cfg.JevKey, Model: cfg.JevModel}
		}
		if cfg.OllamaBase != "" {
			drafter = &ai.Ollama{Base: cfg.OllamaBase, Model: cfg.OllamaModel}
		}
	}
	var mailer mail.Mailer
	if cfg.AgentMailBase != "" && cfg.AgentMailInboxID != "" {
		mailer = &mail.Client{Base: cfg.AgentMailBase, InboxID: cfg.AgentMailInboxID, APIKey: cfg.AgentMailKey}
	}
	gis := routing.NewClient(cfg.InventoryRadius, cfg.RoadRadius)
	return &engine.Engine{
		Store:                st,
		Locate:               gis.Locate,
		Decider:              decider,
		Drafter:              drafter,
		Mail:                 mailer,
		Inbox:                cfg.InboxEmail,
		PublicURL:            cfg.PublicURL,
		StaleAfter:           cfg.StaleAfter,
		NudgeEvery:           cfg.NudgeEvery,
		AllowVerdictOverride: cfg.Mock,
	}, nil
}
