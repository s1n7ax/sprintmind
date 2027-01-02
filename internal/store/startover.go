package store

import (
	"context"
	"fmt"

	"github.com/s1n7ax/sprintmind/internal/domain"
)

// StartOver saves t and, in the same transaction, deletes what the ticket's
// runs and the user's answers made outside its row: rounds, proofs, change
// requests, prototypes and planned waits. The runs stay; t.FreshAfterRun is
// set to the last of them. Doing it again drops what was added meanwhile.
func (s *Store) StartOver(ctx context.Context, t *domain.Ticket) error {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return fmt.Errorf("start over: %w", err)
	}
	defer func() { _ = tx.Rollback() }()
	for _, q := range []string{
		`DELETE FROM rounds WHERE ticket_id = ?`,
		`DELETE FROM proofs WHERE ticket_id = ?`,
		`DELETE FROM change_requests WHERE ticket_id = ?`,
		`DELETE FROM planned_waits WHERE ticket_id = ?`,
		// The next branch is cut from the base branch as it is then.
		`UPDATE ticket_links SET needs_update = 0 WHERE from_id = ?`,
		`UPDATE tickets SET prototypes_json = '[]' WHERE id = ?`,
	} {
		if _, err := tx.ExecContext(ctx, q, t.ID); err != nil {
			return fmt.Errorf("start over: %w", err)
		}
	}
	var last int64
	if err := tx.QueryRowContext(ctx, `UPDATE tickets SET fresh_after_run =
		MAX(fresh_after_run, (SELECT COALESCE(MAX(id), 0) FROM runs WHERE ticket_id = tickets.id))
		WHERE id = ? RETURNING fresh_after_run`, t.ID).Scan(&last); err != nil {
		return notFound(err, "ticket")
	}
	if err := updateTicket(ctx, tx, t); err != nil {
		return err
	}
	if err := tx.Commit(); err != nil {
		return fmt.Errorf("start over: %w", err)
	}
	t.FreshAfterRun = last
	return nil
}
