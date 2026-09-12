package main

import (
	"context"
	"github.com/nats-io/nats.go/jetstream"
	"log"
	"os"
	"strconv"
	"sync"
	"thinkpixelxp/analytics"
	"thinkpixelxp/analytics/clickhouse"
	"thinkpixelxp/backbone"
	"thinkpixelxp/backbone/natsjs"
	cp "thinkpixelxp/controlplane"
	"thinkpixelxp/controlplane/postgres"
	"thinkpixelxp/ledger"
	"thinkpixelxp/ledger/controladapter"
	"thinkpixelxp/objectstore/artifacts"
	"time"
)

func consume(ctx context.Context, c jetstream.Consumer, inbox *backbone.Store, report func(error)) error {
	path := os.Getenv("XP_LEDGER_STORE")
	if path == "" {
		if os.Getenv("XP_CLICKHOUSE_URL") != "" {
			return analytics.ErrInvalid
		}
		return natsjs.RunConsumer(ctx, c, inbox, report)
	}
	resolver, err := artifacts.FromEnvironment()
	if err != nil {
		return ledger.ErrStorage
	}
	count, size := int64(10000), int64(64<<20)
	for name, target := range map[string]*int64{"XP_LEDGER_MAX_RECORDS": &count, "XP_LEDGER_MAX_BYTES": &size} {
		if s := os.Getenv(name); s != "" {
			n, err := strconv.ParseInt(s, 10, 32)
			if err != nil || n < 1 {
				return ledger.ErrCapacity
			}
			*target = n
		}
	}
	connect, stop := context.WithTimeout(ctx, 10*time.Second)
	repo, err := postgres.Open(connect, os.Getenv("XP_DATABASE_URL"))
	stop()
	if err != nil {
		return ledger.ErrStorage
	}
	defer repo.DB.Close()
	project, err := ledger.Open(path, inbox.Scope(), size)
	if err != nil {
		return err
	}
	defer project.Close()
	service := &cp.Service{Repository: repo}
	engine := &ledger.Engine{Source: inbox, Repository: project, Registry: controladapter.Registry{Service: service, Workflows: controladapter.WorkflowFiles{Root: os.Getenv("XP_WORKFLOW_ROOT")}}, Artifacts: controladapter.ArtifactReader{Resolver: resolver}, MaxRecords: int(count), MaxBytes: size}
	child, cancel := context.WithCancel(ctx)
	defer cancel()
	var wg sync.WaitGroup
	if os.Getenv("XP_CLICKHOUSE_URL") != "" {
		sink, err := clickhouse.FromEnvironment(inbox.Scope())
		if err != nil {
			return err
		}
		defer sink.Close()
		wg.Add(1)
		go func() {
			defer wg.Done()
			_ = analytics.Run(child, project, sink, 5*time.Second, func(error) { log.Print("analytical export unavailable; previous generation retained") })
		}()
	}
	wg.Add(1)
	go func() {
		defer wg.Done()
		_ = engine.Run(child, 5*time.Second, func(error) { log.Print("ledger reconciliation unavailable; previous generation retained") })
	}()
	err = natsjs.RunConsumer(child, c, inbox, report)
	cancel()
	wg.Wait()
	return err
}
