// xp-storage provisions a bucket explicitly or uploads an immutable artifact.
package main

import (
	"context"
	"errors"
	"fmt"
	"io"
	"log"
	"os"
	"time"

	store "thinkpixelxp/objectstore"
	"thinkpixelxp/objectstore/s3"
	xp "thinkpixelxp/sdk/go/assignment"
)

func run() error {
	if len(os.Args) < 2 || (os.Args[1] != "create-bucket" && os.Args[1] != "put") || (os.Args[1] == "create-bucket" && len(os.Args) != 2) || (os.Args[1] == "put" && len(os.Args) != 3) {
		return errors.New("usage: xp-storage create-bucket | put FILE")
	}
	client, err := s3.FromEnvironment()
	if err != nil {
		return err
	}
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	if os.Args[1] == "create-bucket" {
		return client.CreateBucket(ctx)
	}
	s, err := client.ForScope(xp.Scope{OrganizationID: os.Getenv("XP_ORGANIZATION_ID"), ProjectID: os.Getenv("XP_PROJECT_ID"), EnvironmentID: os.Getenv("XP_ENVIRONMENT_ID")})
	if err != nil {
		return err
	}
	f, err := os.Open(os.Args[2])
	if err != nil {
		return errors.New("artifact file unavailable")
	}
	defer f.Close()
	b, err := io.ReadAll(io.LimitReader(f, store.DefaultMaxBytes+1))
	if err != nil || int64(len(b)) > store.DefaultMaxBytes {
		return store.ErrIntegrity
	}
	key := store.Key{Family: "artifacts", Digest: store.Digest(b)}
	if err := s.PutObject(ctx, key, b); err != nil {
		return err
	}
	fmt.Println(key.Digest)
	return nil
}

func main() {
	if err := run(); err != nil {
		log.Print(err)
		os.Exit(1)
	}
}
