package main

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strconv"
	"time"

	"go.opentelemetry.io/otel/exporters/otlp/otlptrace/otlptracehttp"
	sdktrace "go.opentelemetry.io/otel/sdk/trace"

	"thinkpixelxp/backbone"
	cp "thinkpixelxp/controlplane"
	"thinkpixelxp/objectstore/artifacts"
	"thinkpixelxp/offline/judge"
	"thinkpixelxp/offline/transport"
	xp "thinkpixelxp/sdk/go/assignment"
)

const judgeUsage = "usage: xp-offline judge submit EVALUATION.json EVALUATOR_ID VERSION INPUT_DIGEST\n" +
	"       xp-offline judge work JOB_ID\n       xp-offline judge result JOB_ID\n" +
	"       xp-offline judge try EVALUATION.json JUDGE.json INPUT_DIGEST\n" +
	"       xp-offline judge publish JUDGE.json EVALUATOR_ID VERSION\n       xp-offline judge explain JOB_ID"

func judgeCommand(ctx context.Context, args []string, output io.Writer) error {
	if len(args) == 0 {
		return errors.New(judgeUsage)
	}
	scope := configuredScope()
	queue := judge.Queue{Scope: scope, Path: os.Getenv("XP_JUDGE_QUEUE")}
	switch args[0] {
	case "try":
		if len(args) != 4 {
			return errors.New(judgeUsage)
		}
		return tryJudge(ctx, scope, args[1], args[2], args[3], output)
	case "publish":
		if len(args) != 4 {
			return errors.New(judgeUsage)
		}
		version, err := strconv.ParseInt(args[3], 10, 32)
		if err != nil || version < 1 || !cp.ValidID(args[2]) || !cp.ValidScope(scope) {
			return errors.New("configure the XP scope and supply a valid judge evaluator ID and version")
		}
		return publishJudge(ctx, scope, args[1], judge.Evaluator{ID: args[2], Version: version}, output)
	case "submit":
		if len(args) != 5 {
			return errors.New(judgeUsage)
		}
		source, err := readFile(args[1], backbone.MaxEventBytes)
		if err != nil {
			return err
		}
		version, err := strconv.ParseInt(args[3], 10, 32)
		if err != nil {
			return errors.New("invalid judge evaluator version")
		}
		job, err := judge.NewJob(scope, source, judge.Evaluator{ID: args[2], Version: version}, args[4])
		if err != nil {
			return err
		}
		if err := queue.Submit(job); err != nil {
			return err
		}
		if err := syncDirectory(filepath.Dir(queue.Path)); err != nil {
			return fmt.Errorf("job %s saved but queue directory sync failed", job.ID)
		}
		_, err = fmt.Fprintln(output, job.ID)
		return err
	case "work", "result", "explain":
		if len(args) != 2 {
			return errors.New(judgeUsage)
		}
		record, err := queue.Load(args[1])
		if err != nil {
			return err
		}
		if args[0] == "work" {
			return workJudge(ctx, queue, record)
		}
		if record.State != "saved" {
			return fmt.Errorf("judge result unavailable while job is %s", record.State)
		}
		if args[0] == "explain" {
			return explainJudge(ctx, scope, record.Event, output)
		}
		_, err = fmt.Fprintln(output, string(record.Event))
		return err
	default:
		return errors.New(judgeUsage)
	}
}

func workJudge(ctx context.Context, queue judge.Queue, record judge.Record) error {
	if record.State != "queued" && record.State != "saved" {
		return errors.New("judge job already claimed and has no saved result")
	}
	timeout, err := duration("XP_OFFLINE_REQUEST_TIMEOUT", 30*time.Second)
	if err != nil {
		return err
	}
	events, err := endpoint("XP_OFFLINE_EVENTS", timeout)
	if err != nil {
		return err
	}
	event := record.Event
	if record.State == "queued" {
		event, err = executeJudge(ctx, queue, record.Job, timeout)
		if err != nil {
			return err
		}
	}
	if err := events.Publish(ctx, event); err != nil {
		return fmt.Errorf("judgment saved for %s but ingress did not confirm custody: %w", record.Job.ID, err)
	}
	return nil
}

func executeJudge(ctx context.Context, queue judge.Queue, job judge.Job, timeout time.Duration) ([]byte, error) {
	producer := os.Getenv("XP_OFFLINE_PRODUCER_ID")
	if !cp.ValidID(producer) {
		return nil, errors.New("configure XP_OFFLINE_PRODUCER_ID")
	}
	registry, err := endpoint("XP_OFFLINE_CONTROL", timeout)
	if err != nil {
		return nil, err
	}
	worker, closeWorker, err := configureJudgeWorker(ctx, queue.Scope, timeout)
	if err != nil {
		return nil, err
	}
	defer closeWorker()
	worker.Producer, worker.Registry = producer, registry
	prepared, err := worker.Prepare(ctx, job)
	if err != nil {
		return nil, err
	}
	if err := queue.Claim(job.ID); err != nil {
		return nil, err
	}
	event, err := worker.Execute(ctx, job, prepared)
	if err != nil {
		return nil, err
	}
	if err := queue.Save(job.ID, event); err != nil {
		return nil, errors.New("could not save judge result after dispatch")
	}
	return event, nil
}

func configureJudgeWorker(ctx context.Context, scope xp.Scope, timeout time.Duration) (judge.Worker, func(), error) {
	token, err := endpointToken("XP_JUDGE_JEV")
	if err != nil {
		return judge.Worker{}, nil, err
	}
	jev, err := transport.NewJev(os.Getenv("XP_JUDGE_JEV_URL"), token, timeout, os.Getenv("XP_ALLOW_LOOPBACK_HTTP") == "1")
	if err != nil {
		return judge.Worker{}, nil, fmt.Errorf("XP_JUDGE_JEV_URL or credential rejected: %w", err)
	}
	resolver, err := artifacts.FromEnvironment()
	if err != nil {
		return judge.Worker{}, nil, errors.New("configured judge artifact resolver unavailable")
	}
	limit, err := judgeMaxChecks()
	if err != nil {
		return judge.Worker{}, nil, err
	}
	provider, err := judgeTraces(ctx)
	if err != nil {
		return judge.Worker{}, nil, err
	}
	worker := judge.Worker{
		Scope: scope, Adapter: jev, Tracer: provider.Tracer("thinkpixelxp.judge"),
		MaxChecks: limit, InferenceTimeout: timeout,
		ReadArtifact: func(ctx context.Context, ref xp.ArtifactReference) ([]byte, error) {
			return readJudgeArtifact(ctx, resolver, scope, ref, timeout)
		},
		WriteArtifact: func(ctx context.Context, ref xp.ArtifactReference, body []byte) error {
			ctx, cancel := context.WithTimeout(ctx, timeout)
			defer cancel()
			return artifacts.Put(ctx, resolver, scope, ref, body)
		},
	}
	return worker, func() {
		ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
		defer cancel()
		_ = provider.Shutdown(ctx)
	}, nil
}

func judgeTraces(ctx context.Context) (*sdktrace.TracerProvider, error) {
	endpoint := os.Getenv("XP_JUDGE_OTLP_TRACES_URL")
	if endpoint == "" {
		return sdktrace.NewTracerProvider(), nil
	}
	u, err := url.Parse(endpoint)
	if err != nil || u.Hostname() == "" || u.User != nil || u.RawQuery != "" || u.ForceQuery || u.Fragment != "" ||
		u.Path == "" || u.Path == "/" || u.Scheme != "https" && !(u.Scheme == "http" &&
		os.Getenv("XP_ALLOW_LOOPBACK_HTTP") == "1" && net.ParseIP(u.Hostname()).IsLoopback()) {
		return nil, errors.New("XP_JUDGE_OTLP_TRACES_URL requires a trusted HTTPS trace endpoint or explicitly allowed loopback HTTP")
	}
	client := &http.Client{
		Transport:     &http.Transport{ForceAttemptHTTP2: true},
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
		Timeout:       2 * time.Second,
	}
	exporter, err := otlptracehttp.New(ctx, otlptracehttp.WithEndpointURL(endpoint), otlptracehttp.WithHTTPClient(client),
		otlptracehttp.WithRetry(otlptracehttp.RetryConfig{Enabled: false}))
	if err != nil {
		return nil, errors.New("could not configure judge trace exporter")
	}
	return sdktrace.NewTracerProvider(sdktrace.WithBatcher(exporter)), nil
}
