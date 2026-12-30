package main

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"time"

	"thinkpixelxp/backbone"
	cp "thinkpixelxp/controlplane"
	"thinkpixelxp/objectstore"
	"thinkpixelxp/objectstore/s3"
	"thinkpixelxp/offline"
	xp "thinkpixelxp/sdk/go/assignment"
)

func readTrajectory(ctx context.Context, path string, output io.Writer) error {
	scope := configuredScope()
	if !cp.ValidScope(scope) {
		return errors.New("configure the XP scope")
	}
	body, err := readFile(path, backbone.MaxEventBytes)
	if err != nil {
		return err
	}
	if _, err := backbone.Parse(body); err != nil {
		return errors.New("invalid saved evaluation envelope")
	}
	var event struct {
		Scope   xp.Scope `json:"scope"`
		Type    string   `json:"event_type"`
		Payload struct {
			EvaluationID string                 `json:"evaluation_id"`
			Status       string                 `json:"status"`
			Artifacts    []xp.ArtifactReference `json:"artifacts"`
			Target       struct {
				Purpose string `json:"execution_purpose"`
			} `json:"target"`
		} `json:"payload"`
	}
	if json.Unmarshal(body, &event) != nil || event.Scope != scope || event.Type != "evaluation" ||
		(event.Payload.Target.Purpose != "offline" && event.Payload.Target.Purpose != "replay") {
		return errors.New("saved offline evaluation does not match the configured scope")
	}
	var digest string
	for _, artifact := range event.Payload.Artifacts {
		if artifact.MediaType != offline.TrajectoryMediaType {
			continue
		}
		if digest != "" {
			return errors.New("saved evaluation has ambiguous trajectory references")
		}
		digest = artifact.Digest
	}
	if digest == "" {
		return errors.New("saved evaluation has no retained trajectory summary")
	}
	timeout, err := duration("XP_OFFLINE_REQUEST_TIMEOUT", 30*time.Second)
	if err != nil {
		return err
	}
	client, err := s3.FromEnvironment()
	if err != nil {
		return errors.New("configured trajectory storage unavailable")
	}
	store, err := client.ForScope(scope)
	if err != nil {
		return err
	}
	ctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	body, err = store.GetObject(ctx, objectstore.Key{Family: "artifacts", Digest: digest})
	if err != nil {
		return errors.New("could not read and verify the retained trajectory summary")
	}
	if err := offline.ValidateTrajectory(body, event.Payload.EvaluationID, event.Payload.Status); err != nil {
		return err
	}
	_, err = output.Write(body)
	return err
}
