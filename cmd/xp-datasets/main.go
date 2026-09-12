// xp-datasets prepares immutable snapshot artifacts, not control-plane publication.
package main

import (
	"context"
	"errors"
	"fmt"
	"io"
	"log"
	"os"
	"thinkpixelxp/datasets"
	"thinkpixelxp/objectstore/s3"
	xp "thinkpixelxp/sdk/go/assignment"
	"time"
)

func run() error {
	if len(os.Args) != 3 || os.Args[1] != "create" {
		return errors.New("usage: xp-datasets create DRAFT.json")
	}
	f, err := os.Open(os.Args[2])
	if err != nil {
		return errors.New("dataset draft unavailable")
	}
	defer f.Close()
	draft, err := io.ReadAll(io.LimitReader(f, datasets.MaxBytes+1))
	if err != nil || len(draft) > datasets.MaxBytes {
		return datasets.ErrInvalid
	}
	client, err := s3.FromEnvironment()
	if err != nil {
		return err
	}
	scope := xp.Scope{OrganizationID: os.Getenv("XP_ORGANIZATION_ID"), ProjectID: os.Getenv("XP_PROJECT_ID"), EnvironmentID: os.Getenv("XP_ENVIRONMENT_ID")}
	blobs, err := client.ForScope(scope)
	if err != nil {
		return err
	}
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()
	metadata, err := (datasets.Service{Scope: scope, Blobs: blobs}).Create(ctx, draft)
	if err != nil {
		return err
	}
	fmt.Println(string(metadata))
	return nil
}
func main() {
	if err := run(); err != nil {
		log.Print(err)
		os.Exit(1)
	}
}
