package biz

import (
	"context"
	"fmt"
	"strings"
)

// TicketStatuses lists the valid ticket statuses.
var TicketStatuses = []string{"open", "pending", "resolved", "closed"}

// TicketPriorities lists the valid ticket priorities.
var TicketPriorities = []string{"low", "normal", "high", "urgent"}

// ListTicketsParams filters the ticket list.
type ListTicketsParams struct {
	Status   string
	Priority string
	Limit    int
	Offset   int
}

const ticketCols = `t.id, t.customer_id, t.order_id, t.subject, t.body, t.status, t.priority,
	t.assignee, t.created_at, t.updated_at, t.resolved_at,
	(c.first_name || ' ' || c.last_name) AS customer_name`

// ListTickets returns a page of tickets and the total count.
func (s *Store) ListTickets(ctx context.Context, p ListTicketsParams) ([]Ticket, int, error) {
	for _, status := range []string{p.Status} {
		if status != "" && !contains(TicketStatuses, status) {
			return nil, 0, fmt.Errorf("invalid ticket status %q: use one of %s", status, strings.Join(TicketStatuses, ", "))
		}
	}
	if p.Priority != "" && !contains(TicketPriorities, p.Priority) {
		return nil, 0, fmt.Errorf("invalid priority %q: use one of %s", p.Priority, strings.Join(TicketPriorities, ", "))
	}

	w := &whereBuilder{}
	if p.Status != "" {
		w.add("t.status = $%d", p.Status)
	}
	if p.Priority != "" {
		w.add("t.priority = $%d", p.Priority)
	}

	var total int
	if err := s.DB.GetContext(ctx, &total,
		"SELECT count(*) FROM biz.tickets t"+w.sql(), w.args...); err != nil {
		return nil, 0, fmt.Errorf("count tickets: %w", err)
	}

	var out []Ticket
	q := "SELECT " + ticketCols + " FROM biz.tickets t JOIN biz.customers c ON c.id = t.customer_id" +
		w.sql() + fmt.Sprintf(" ORDER BY t.updated_at DESC, t.id DESC LIMIT $%d OFFSET $%d", len(w.args)+1, len(w.args)+2)
	if err := s.DB.SelectContext(ctx, &out, q, append(w.args, p.Limit, p.Offset)...); err != nil {
		return nil, 0, fmt.Errorf("list tickets: %w", err)
	}
	return out, total, nil
}

// SearchTickets matches subject or body with ILIKE.
func (s *Store) SearchTickets(ctx context.Context, query, status string, limit int) ([]Ticket, error) {
	if status != "" && !contains(TicketStatuses, status) {
		return nil, fmt.Errorf("invalid ticket status %q", status)
	}
	clauses := []string{"(t.subject ILIKE $1 OR t.body ILIKE $1)"}
	args := []any{"%" + query + "%"}
	if status != "" {
		args = append(args, status)
		clauses = append(clauses, fmt.Sprintf("t.status = $%d", len(args)))
	}
	args = append(args, limit)
	q := "SELECT " + ticketCols + " FROM biz.tickets t JOIN biz.customers c ON c.id = t.customer_id WHERE " +
		strings.Join(clauses, " AND ") + fmt.Sprintf(" ORDER BY t.updated_at DESC LIMIT $%d", len(args))

	var out []Ticket
	if err := s.DB.SelectContext(ctx, &out, q, args...); err != nil {
		return nil, fmt.Errorf("search tickets: %w", err)
	}
	return out, nil
}

// TicketDetail is a ticket with its message thread (can be large).
type TicketDetail struct {
	Ticket   Ticket          `json:"ticket" jsonschema:"the ticket itself"`
	Messages []TicketMessage `json:"messages" jsonschema:"conversation thread, oldest first"`
}

// GetTicket returns a ticket and its full thread.
func (s *Store) GetTicket(ctx context.Context, id int64) (*TicketDetail, error) {
	var d TicketDetail
	err := s.DB.QueryRowxContext(ctx, `
		SELECT t.id AS "ticket.id", t.customer_id AS "ticket.customer_id", t.order_id AS "ticket.order_id",
		       t.subject AS "ticket.subject", t.body AS "ticket.body", t.status AS "ticket.status",
		       t.priority AS "ticket.priority", t.assignee AS "ticket.assignee",
		       t.created_at AS "ticket.created_at", t.updated_at AS "ticket.updated_at",
		       t.resolved_at AS "ticket.resolved_at",
		       (c.first_name || ' ' || c.last_name) AS "ticket.customer_name"
		FROM biz.tickets t JOIN biz.customers c ON c.id = t.customer_id
		WHERE t.id = $1`, id).StructScan(&d)
	if err != nil {
		return nil, wrapNotFound("get ticket", err)
	}
	messages, err := s.TicketMessages(ctx, id, 0)
	if err != nil {
		return nil, err
	}
	d.Messages = messages
	return &d, nil
}

// TicketMessages returns the thread of a ticket.
func (s *Store) TicketMessages(ctx context.Context, ticketID int64, limit int) ([]TicketMessage, error) {
	if limit <= 0 || limit > 500 {
		limit = 500
	}
	var out []TicketMessage
	err := s.DB.SelectContext(ctx, &out, `
		SELECT id, ticket_id, author, body, created_at
		FROM biz.ticket_messages WHERE ticket_id = $1
		ORDER BY created_at, id LIMIT $2`, ticketID, limit)
	if err != nil {
		return nil, fmt.Errorf("ticket messages: %w", err)
	}
	if len(out) == 0 {
		// Distinguish "unknown ticket" from "no messages" (seeded tickets
		// always have at least the opening message).
		var exists bool
		if err := s.DB.GetContext(ctx, &exists,
			"SELECT EXISTS (SELECT 1 FROM biz.tickets WHERE id = $1)", ticketID); err != nil {
			return nil, fmt.Errorf("ticket messages: exists: %w", err)
		}
		if !exists {
			return nil, ErrNotFound
		}
	}
	return out, nil
}

// UpdateTicketStatus changes a ticket status, stamps resolution when
// relevant and appends a system message when a note is provided.
func (s *Store) UpdateTicketStatus(ctx context.Context, ticketID int64, status, note string) (*TicketDetail, error) {
	if !contains(TicketStatuses, status) {
		return nil, fmt.Errorf("invalid ticket status %q: use one of %s", status, strings.Join(TicketStatuses, ", "))
	}

	tx, err := s.DB.BeginTxx(ctx, nil)
	if err != nil {
		return nil, fmt.Errorf("begin tx: %w", err)
	}
	defer func() { _ = tx.Rollback() }()

	var t Ticket
	err = tx.GetContext(ctx, &t, `
		SELECT id, customer_id, order_id, subject, body, status, priority, assignee,
		       created_at, updated_at, resolved_at
		FROM biz.tickets WHERE id = $1 FOR UPDATE`, ticketID)
	if err != nil {
		return nil, wrapNotFound("update ticket status: get ticket", err)
	}

	if status == "resolved" || status == "closed" {
		if _, err := tx.ExecContext(ctx, `
			UPDATE biz.tickets
			SET status = $1, resolved_at = coalesce(resolved_at, now()), updated_at = now()
			WHERE id = $2`, status, ticketID); err != nil {
			return nil, fmt.Errorf("update ticket status: %w", err)
		}
	} else {
		if _, err := tx.ExecContext(ctx, `
			UPDATE biz.tickets SET status = $1, updated_at = now() WHERE id = $2`,
			status, ticketID); err != nil {
			return nil, fmt.Errorf("update ticket status: %w", err)
		}
	}
	if note != "" {
		if _, err := tx.ExecContext(ctx, `
			INSERT INTO biz.ticket_messages (ticket_id, author, body, created_at)
			VALUES ($1, 'system', $2, now())`, ticketID, note); err != nil {
			return nil, fmt.Errorf("update ticket status: note: %w", err)
		}
	}
	if err := tx.Commit(); err != nil {
		return nil, fmt.Errorf("update ticket status: commit: %w", err)
	}
	return s.GetTicket(ctx, ticketID)
}

// AddTicketMessage appends a message to a ticket and reopens it when needed.
func (s *Store) AddTicketMessage(ctx context.Context, ticketID int64, author, body string) (*TicketMessage, error) {
	switch author {
	case "customer", "agent", "system":
	default:
		return nil, fmt.Errorf("author must be customer, agent or system")
	}
	if body == "" {
		return nil, fmt.Errorf("message body must not be empty")
	}

	tx, err := s.DB.BeginTxx(ctx, nil)
	if err != nil {
		return nil, fmt.Errorf("begin tx: %w", err)
	}
	defer func() { _ = tx.Rollback() }()

	var m TicketMessage
	err = tx.GetContext(ctx, &m, `
		INSERT INTO biz.ticket_messages (ticket_id, author, body, created_at)
		VALUES ($1, $2, $3, now())
		RETURNING id, ticket_id, author, body, created_at`, ticketID, author, body)
	if err != nil {
		return nil, fmt.Errorf("add ticket message: %w", err)
	}
	if _, err := tx.ExecContext(ctx, `
		UPDATE biz.tickets SET updated_at = now(),
			status = CASE WHEN status = 'closed' THEN 'open' ELSE status END
		WHERE id = $1`, ticketID); err != nil {
		return nil, fmt.Errorf("add ticket message: touch ticket: %w", err)
	}
	if err := tx.Commit(); err != nil {
		return nil, fmt.Errorf("add ticket message: commit: %w", err)
	}
	return &m, nil
}

func contains(list []string, v string) bool {
	for _, s := range list {
		if s == v {
			return true
		}
	}
	return false
}
