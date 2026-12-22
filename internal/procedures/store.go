// SPDX-FileCopyrightText: 2026 The nerdui Authors
// SPDX-License-Identifier: AGPL-3.0-only

package procedures

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"time"

	"github.com/containerd/errdefs"

	"github.com/pessom/nerdui/internal/store"
	"github.com/pessom/nerdui/internal/store/db"
)

// Service stores procedures.
type Service struct {
	Store *store.Store
	Now   func() time.Time
}

func (s *Service) now() time.Time {
	if s.Now != nil {
		return s.Now()
	}
	return time.Now()
}

func rfc(ms int64) string {
	if ms == 0 {
		return ""
	}
	return time.UnixMilli(ms).UTC().Format(time.RFC3339)
}

func toProcedure(r db.Procedure) (Procedure, error) {
	p := Procedure{
		ID: r.ID, Name: r.Name, Description: r.Description, Owner: r.Owner, OwnerID: r.OwnerID.Int64,
		CreatedAt: rfc(r.CreatedAt), UpdatedAt: rfc(r.UpdatedAt), LastRunAt: rfc(r.LastRunAt),
		LastStatus: r.LastStatus, LastJob: r.LastJob,
	}
	if err := json.Unmarshal([]byte(r.Stages), &p.Stages); err != nil {
		return Procedure{}, fmt.Errorf("procedure %d: %w", r.ID, err)
	}
	return p, nil
}

func notFound(err error, id int64) error {
	if store.IsNotFound(err) {
		return fmt.Errorf("%w: procedure %d", errdefs.ErrNotFound, id)
	}
	return err
}

// List returns every procedure by name.
func (s *Service) List(ctx context.Context) ([]Procedure, error) {
	rows, err := s.Store.Read().ListProcedures(ctx)
	if err != nil {
		return nil, err
	}
	out := make([]Procedure, 0, len(rows))
	for _, r := range rows {
		p, err := toProcedure(r)
		if err != nil {
			return nil, err
		}
		out = append(out, p)
	}
	return out, nil
}

// Get returns one procedure.
func (s *Service) Get(ctx context.Context, id int64) (Procedure, error) {
	r, err := s.Store.Read().GetProcedure(ctx, id)
	if err != nil {
		return Procedure{}, notFound(err, id)
	}
	return toProcedure(r)
}

// Save creates (id 0) or replaces a procedure; the saving user becomes its owner. The caller
// checks that the user may do what it does.
func (s *Service) Save(ctx context.Context, id int64, p Procedure, ownerID int64, owner string) (Procedure, error) {
	if err := p.Validate(); err != nil {
		return Procedure{}, err
	}
	stages, err := json.Marshal(p.Stages)
	if err != nil {
		return Procedure{}, err
	}
	oid := sql.NullInt64{Int64: ownerID, Valid: ownerID > 0}
	now := s.now().UnixMilli()
	var r db.Procedure
	if id == 0 {
		r, err = s.Store.Write().CreateProcedure(ctx, db.CreateProcedureParams{
			Name: p.Name, Description: p.Description, Stages: string(stages), OwnerID: oid, Owner: owner, Now: now,
		})
	} else {
		r, err = s.Store.Write().UpdateProcedure(ctx, db.UpdateProcedureParams{
			ID: id, Name: p.Name, Description: p.Description, Stages: string(stages), OwnerID: oid, Owner: owner, Now: now,
		})
	}
	if store.IsUniqueViolation(err) {
		return Procedure{}, fmt.Errorf("%w: a procedure named %q exists", errdefs.ErrAlreadyExists, p.Name)
	}
	if err != nil {
		return Procedure{}, notFound(err, id)
	}
	return toProcedure(r)
}

// Delete removes a procedure.
func (s *Service) Delete(ctx context.Context, id int64) error {
	n, err := s.Store.Write().DeleteProcedure(ctx, id)
	if err == nil && n == 0 {
		err = sql.ErrNoRows
	}
	return notFound(err, id)
}

// SetLastRun records the newest run of a procedure; an empty job keeps the recorded one.
func (s *Service) SetLastRun(ctx context.Context, id int64, status, job string) error {
	return s.Store.Write().SetProcedureLastRun(ctx, db.SetProcedureLastRunParams{
		ID: id, LastRunAt: s.now().UnixMilli(), LastStatus: status, LastJob: job,
	})
}
