package shadow

import (
	"errors"
	"slices"

	"thinkpixelxp/contracts"
	cp "thinkpixelxp/controlplane"
	"thinkpixelxp/objectstore"
	xp "thinkpixelxp/sdk/go/assignment"
	"thinkpixelxp/sdk/go/localstore"
)

type assignedServingConfig struct {
	SnapshotFile      string `json:"snapshot_file"`
	EligibilityFile   string `json:"eligibility_file"`
	SubjectFile       string `json:"subject_file"`
	AssignmentPath    string `json:"assignment_path"`
	ExperimentID      string `json:"experiment_id"`
	ExperimentVersion int64  `json:"experiment_version"`
	VariantID         string `json:"variant_id"`
}

type assignedLane struct {
	decisions *xp.Client
	config    assignedServingConfig
	pipeline  xp.PipelineReference
	subject   xp.Subject
}

// A shared eligibility artifact lets different variant owners bind their own
// subjects to the same immutable experiment eligibility.
func readAssignedSubject(cfg assignedServingConfig) (xp.Subject, string, error) {
	eligibility, err := loadFile(cfg.EligibilityFile, 64<<10)
	if err != nil {
		return xp.Subject{}, "", err
	}
	body := eligibility
	if cfg.SubjectFile != "" {
		body, err = loadFile(cfg.SubjectFile, 64<<10)
	}
	var subject xp.Subject
	if err != nil || !decode(contracts.Semantic+"Subject", body, &subject) || subject.Unit == "workflow_instance" {
		return xp.Subject{}, "", errors.New("invalid stateless serving subject")
	}
	if cfg.SubjectFile != "" {
		var group struct {
			Subjects []xp.Subject `json:"subjects"`
		}
		if !decode(breakerEligibilitySchema, eligibility, &group) || !slices.Contains(group.Subjects, subject) {
			return xp.Subject{}, "", errors.New("serving subject missing from published eligibility")
		}
	}
	return subject, objectstore.Digest(eligibility), nil
}

func openAssigned(scope xp.Scope, pipeline xp.PipelineReference, cfg assignedServingConfig) (*assignedLane, func(), error) {
	if !cp.ValidID(cfg.ExperimentID) || cfg.ExperimentVersion <= 0 || !cp.ValidID(cfg.VariantID) || cfg.AssignmentPath == "" {
		return nil, nil, errors.New("assigned serving requires a published variant and assignment store")
	}
	snapshotBody, err := loadFile(cfg.SnapshotFile, 8<<20)
	if err != nil {
		return nil, nil, err
	}
	snapshot, err := xp.ParseSnapshot(snapshotBody)
	if err != nil || snapshot.Scope != scope {
		return nil, nil, errors.New("invalid published serving snapshot")
	}
	subject, eligibilityDigest, err := readAssignedSubject(cfg)
	if err != nil {
		return nil, nil, err
	}
	eligible := func(ref xp.ArtifactReference, candidate xp.Subject) (bool, error) {
		return ref.Digest == eligibilityDigest && ref.MediaType == "application/json" && candidate == subject, nil
	}
	matching := false
	for _, experiment := range snapshot.Experiments {
		if experiment.ExperimentID != cfg.ExperimentID || experiment.ExperimentVersion != cfg.ExperimentVersion {
			continue
		}
		approved, _ := eligible(experiment.Eligibility, subject)
		for _, variant := range experiment.Variants {
			if approved && experiment.RandomizationUnit == subject.Unit && variant.VariantID == cfg.VariantID && variant.Pipeline == pipeline {
				matching = true
			}
		}
	}
	if !matching {
		return nil, nil, errors.New("published snapshot does not match the assigned variant and subject artifact")
	}

	store, err := localstore.Open(cfg.AssignmentPath)
	if err != nil {
		return nil, nil, err
	}
	decisions, err := xp.NewClient(scope, eligible, xp.Options{Store: store})
	if err != nil || !decisions.Refresh(snapshot) {
		store.Close()
		return nil, nil, errors.New("serving snapshot rejected by assignment SDK")
	}
	return &assignedLane{decisions: decisions, config: cfg, pipeline: pipeline, subject: subject},
		func() { store.Close() }, nil
}

func (a *assignedLane) matches(assignment xp.Assignment) bool {
	return assignment.ExperimentID == a.config.ExperimentID && assignment.ExperimentVersion == a.config.ExperimentVersion &&
		assignment.VariantID == a.config.VariantID && assignment.Pipeline == a.pipeline && assignment.Subject == a.subject
}

func (a *assignedLane) decide() *xp.Assignment {
	result, err := a.decisions.Decide(a.config.ExperimentID, a.subject, "production", "")
	if err != nil || result.Assignment == nil || !a.matches(*result.Assignment) {
		return nil
	}
	return result.Assignment
}
