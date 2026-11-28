package biz

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"strings"
	"time"
)

// InvoiceStatuses lists the valid invoice statuses.
var InvoiceStatuses = []string{"draft", "issued", "paid", "overdue", "void"}

func isNoRows(err error) bool { return errors.Is(err, sql.ErrNoRows) }

// ListInvoicesParams filters the invoice list.
type ListInvoicesParams struct {
	Status      string
	IssuedAfter *time.Time
	Limit       int
	Offset      int
}

const invoiceCols = `i.id, i.order_id, i.invoice_number, i.amount, i.tax_amount,
	i.status, i.issued_at, i.due_at, i.paid_at`

// ListInvoices returns a page of invoices and the total count.
func (s *Store) ListInvoices(ctx context.Context, p ListInvoicesParams) ([]Invoice, int, error) {
	if p.Status != "" && !contains(InvoiceStatuses, p.Status) {
		return nil, 0, fmt.Errorf("invalid invoice status %q: use one of %s", p.Status, strings.Join(InvoiceStatuses, ", "))
	}
	w := &whereBuilder{}
	if p.Status != "" {
		w.add("i.status = $%d", p.Status)
	}
	if p.IssuedAfter != nil {
		w.add("i.issued_at >= $%d", *p.IssuedAfter)
	}

	var total int
	if err := s.DB.GetContext(ctx, &total,
		"SELECT count(*) FROM biz.invoices i"+w.sql(), w.args...); err != nil {
		return nil, 0, fmt.Errorf("count invoices: %w", err)
	}

	var out []Invoice
	q := "SELECT " + invoiceCols + " FROM biz.invoices i" +
		w.sql() + fmt.Sprintf(" ORDER BY i.issued_at DESC, i.id DESC LIMIT $%d OFFSET $%d", len(w.args)+1, len(w.args)+2)
	if err := s.DB.SelectContext(ctx, &out, q, append(w.args, p.Limit, p.Offset)...); err != nil {
		return nil, 0, fmt.Errorf("list invoices: %w", err)
	}
	return out, total, nil
}

// SearchInvoices matches invoice number or related order id.
func (s *Store) SearchInvoices(ctx context.Context, query string, limit int) ([]Invoice, error) {
	var out []Invoice
	err := s.DB.SelectContext(ctx, &out, `
		SELECT `+invoiceCols+` FROM biz.invoices i
		WHERE i.invoice_number ILIKE $1 OR i.order_id::text = $1
		ORDER BY i.issued_at DESC LIMIT $2`, "%"+query+"%", limit)
	if err != nil {
		return nil, fmt.Errorf("search invoices: %w", err)
	}
	return out, nil
}

// InvoiceDetail is an invoice with its payments.
type InvoiceDetail struct {
	Invoice  Invoice   `json:"invoice" jsonschema:"the invoice itself"`
	Payments []Payment `json:"payments" jsonschema:"payment attempts against the invoice"`
}

// GetInvoice returns an invoice with its payments.
func (s *Store) GetInvoice(ctx context.Context, id int64) (*InvoiceDetail, error) {
	var d InvoiceDetail
	err := s.DB.QueryRowxContext(ctx,
		`SELECT i.id AS "invoice.id", i.order_id AS "invoice.order_id", i.invoice_number AS "invoice.invoice_number",
		        i.amount AS "invoice.amount", i.tax_amount AS "invoice.tax_amount", i.status AS "invoice.status",
		        i.issued_at AS "invoice.issued_at", i.due_at AS "invoice.due_at", i.paid_at AS "invoice.paid_at"
		 FROM biz.invoices i WHERE i.id = $1`, id).StructScan(&d)
	if err != nil {
		return nil, wrapNotFound("get invoice", err)
	}
	payments, err := s.InvoicePayments(ctx, id)
	if err != nil {
		return nil, err
	}
	d.Payments = payments
	return &d, nil
}

// InvoicePayments lists payments of an invoice.
func (s *Store) InvoicePayments(ctx context.Context, invoiceID int64) ([]Payment, error) {
	var out []Payment
	err := s.DB.SelectContext(ctx, &out, `
		SELECT id, invoice_id, amount, method, status, created_at
		FROM biz.payments WHERE invoice_id = $1 ORDER BY created_at, id`, invoiceID)
	if err != nil {
		return nil, fmt.Errorf("invoice payments: %w", err)
	}
	return out, nil
}

// OverdueInvoices lists unpaid invoices past their due date.
func (s *Store) OverdueInvoices(ctx context.Context, daysLate, limit int) ([]Invoice, int, error) {
	var out []Invoice
	err := s.DB.SelectContext(ctx, &out, `
		SELECT `+invoiceCols+` FROM biz.invoices i
		WHERE i.status IN ('issued', 'overdue')
		  AND i.due_at < now() - make_interval(days => $1)
		ORDER BY i.due_at ASC LIMIT $2`, daysLate, limit)
	if err != nil {
		return nil, 0, fmt.Errorf("overdue invoices: %w", err)
	}
	return out, len(out), nil
}

// UnpaidTotals aggregates outstanding invoices.
type UnpaidTotals struct {
	Count      int     `db:"count" json:"count" jsonschema:"number of issued or overdue invoices"`
	Amount     float64 `db:"amount" json:"amount" jsonschema:"outstanding amount (tax included)"`
	OldestDays float64 `db:"oldest_days" json:"oldest_days" jsonschema:"days since the oldest unpaid due date"`
}

// UnpaidTotals computes outstanding aggregates.
func (s *Store) UnpaidTotals(ctx context.Context) (*UnpaidTotals, error) {
	var out UnpaidTotals
	err := s.DB.GetContext(ctx, &out, `
		SELECT count(*) AS count,
		       coalesce(sum(amount + tax_amount), 0) AS amount,
		       coalesce(extract(epoch FROM (now() - min(due_at))) / 86400, 0) AS oldest_days
		FROM biz.invoices
		WHERE status IN ('issued', 'overdue')`)
	if err != nil {
		return nil, fmt.Errorf("unpaid totals: %w", err)
	}
	return &out, nil
}

// CategoryRevenue is revenue grouped by product category.
type CategoryRevenue struct {
	Category  string  `db:"category" json:"category" jsonschema:"product category"`
	ItemsSold int     `db:"items_sold" json:"items_sold" jsonschema:"units sold"`
	Orders    int     `db:"orders" json:"orders" jsonschema:"distinct orders containing the category"`
	Revenue   float64 `db:"revenue" json:"revenue" jsonschema:"revenue for the category"`
}

// RevenueByCategory aggregates item revenue by product category over the
// last N months.
func (s *Store) RevenueByCategory(ctx context.Context, months int) ([]CategoryRevenue, error) {
	var out []CategoryRevenue
	err := s.DB.SelectContext(ctx, &out, `
		SELECT p.category, sum(i.quantity) AS items_sold,
		       count(DISTINCT i.order_id) AS orders,
		       sum(i.line_total) AS revenue
		FROM biz.order_items i
		JOIN biz.products p ON p.id = i.product_id
		JOIN biz.orders o ON o.id = i.order_id
		WHERE o.status NOT IN ('cancelled')
		  AND o.placed_at >= date_trunc('month', now()) - make_interval(months => $1 - 1)
		GROUP BY p.category ORDER BY revenue DESC`, months)
	if err != nil {
		return nil, fmt.Errorf("revenue by category: %w", err)
	}
	return out, nil
}

// CreateRefund refunds an order: records the refund, marks the payment
// refunded, sets the order status and appends an order event.
func (s *Store) CreateRefund(ctx context.Context, orderID int64, amount float64, reason string) (*Refund, error) {
	if amount <= 0 {
		return nil, fmt.Errorf("refund amount must be positive")
	}
	if reason == "" {
		return nil, fmt.Errorf("a refund reason is required")
	}

	tx, err := s.DB.BeginTxx(ctx, nil)
	if err != nil {
		return nil, fmt.Errorf("begin tx: %w", err)
	}
	defer func() { _ = tx.Rollback() }()

	var paid float64
	err = tx.GetContext(ctx, &paid, `
		SELECT coalesce(sum(o.total_amount), 0)
		FROM biz.orders o WHERE o.id = $1 AND o.status IN ('paid', 'shipped', 'delivered', 'refunded')`,
		orderID)
	if err != nil {
		return nil, wrapNotFound("create refund: order", err)
	}
	if paid == 0 {
		return nil, fmt.Errorf("order %d is not in a refundable state", orderID)
	}

	var already *float64
	if err := tx.GetContext(ctx, &already, `
		SELECT sum(amount) FROM biz.refunds WHERE order_id = $1`, orderID); err != nil {
		return nil, fmt.Errorf("create refund: previous refunds: %w", err)
	}
	remaining := paid
	if already != nil {
		remaining -= *already
	}
	if amount > remaining+0.001 {
		return nil, fmt.Errorf("refund %.2f exceeds the refundable remainder %.2f for order %d", amount, remaining, orderID)
	}

	var r Refund
	err = tx.GetContext(ctx, &r, `
		INSERT INTO biz.refunds (order_id, amount, reason, created_at)
		VALUES ($1, $2, $3, now())
		RETURNING id, order_id, amount, reason, created_at`, orderID, amount, reason)
	if err != nil {
		return nil, fmt.Errorf("create refund: insert: %w", err)
	}
	if _, err := tx.ExecContext(ctx, `
		UPDATE biz.payments SET status = 'refunded'
		WHERE status = 'succeeded' AND invoice_id = (
			SELECT id FROM biz.invoices WHERE order_id = $1 AND status NOT IN ('void')
		)`, orderID); err != nil {
		return nil, fmt.Errorf("create refund: payment: %w", err)
	}
	if _, err := tx.ExecContext(ctx, `
		UPDATE biz.orders SET status = 'refunded' WHERE id = $1`, orderID); err != nil {
		return nil, fmt.Errorf("create refund: order status: %w", err)
	}
	if _, err := tx.ExecContext(ctx, `
		INSERT INTO biz.order_events (order_id, event_type, payload, created_at)
		VALUES ($1, 'refund_issued', $2, now())`, orderID, JSONB{
		"amount": amount,
		"reason": reason,
	}); err != nil {
		return nil, fmt.Errorf("create refund: event: %w", err)
	}
	if err := tx.Commit(); err != nil {
		return nil, fmt.Errorf("create refund: commit: %w", err)
	}
	return &r, nil
}

// VoidInvoice voids a draft, issued or overdue invoice.
func (s *Store) VoidInvoice(ctx context.Context, invoiceID int64, reason string) (*Invoice, error) {
	if reason == "" {
		return nil, fmt.Errorf("a void reason is required")
	}
	var i Invoice
	err := s.DB.GetContext(ctx, &i, `
		UPDATE biz.invoices SET status = 'void'
		WHERE id = $1 AND status IN ('draft', 'issued', 'overdue')
		RETURNING `+invoiceCols, invoiceID)
	if isNoRows(err) {
		var exists bool
		if qerr := s.DB.GetContext(ctx, &exists,
			"SELECT EXISTS (SELECT 1 FROM biz.invoices WHERE id = $1)", invoiceID); qerr != nil {
			return nil, fmt.Errorf("void invoice: exists: %w", qerr)
		}
		if !exists {
			return nil, ErrNotFound
		}
		return nil, fmt.Errorf("invoice %d cannot be voided from its current state", invoiceID)
	}
	if err != nil {
		return nil, fmt.Errorf("void invoice: %w", err)
	}
	return &i, nil
}
