// Package seed generates and loads the demonstration business database
// (schema "biz"): customers, products, orders, order items, order events,
// tickets, ticket messages, invoices, payments and refunds.
// Generation is deterministic (fixed random seed) and reloadable.
package seed

import (
	"context"
	"fmt"
	"math/rand"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/codemode/codemode/internal/biz"
)

// Counts of generated rows.
const (
	nCustomers = 2000
	nProducts  = 500
	nOrders    = 50000
	nTickets   = 10000
)

// Result summarizes a seed run.
type Result struct {
	Customers   int
	Products    int
	Orders      int
	OrderItems  int
	OrderEvents int
	Tickets     int
	TicketMsgs  int
	Invoices    int
	Payments    int
	Refunds     int
	Duration    time.Duration
}

// Run recreates the biz schema and loads fresh demo data.
func Run(ctx context.Context, dsn string) (*Result, error) {
	started := time.Now()
	pool, err := pgxpool.New(ctx, dsn)
	if err != nil {
		return nil, fmt.Errorf("seed: open pool: %w", err)
	}
	defer pool.Close()

	conn, err := pool.Acquire(ctx)
	if err != nil {
		return nil, fmt.Errorf("seed: acquire conn: %w", err)
	}
	defer conn.Release()

	if _, err := conn.Exec(ctx, biz.DDL); err != nil {
		return nil, fmt.Errorf("seed: create schema: %w", err)
	}

	rng := rand.New(rand.NewSource(42)) //nolint:gosec // deterministic demo data
	res := &Result{}

	// ------------------------------------------------------------------
	customers := genCustomers(rng)
	if err := copyRows(ctx, conn, "biz.customers",
		[]string{"id", "first_name", "last_name", "email", "phone", "city", "country", "segment", "is_active", "created_at"},
		len(customers), func(i int) []any {
			c := customers[i]
			return []any{c.id, c.firstName, c.lastName, c.email, c.phone, c.city, c.country, c.segment, c.isActive, c.createdAt}
		}); err != nil {
		return nil, err
	}
	res.Customers = len(customers)

	// ------------------------------------------------------------------
	products := genProducts(rng)
	if err := copyRows(ctx, conn, "biz.products",
		[]string{"id", "sku", "name", "category", "unit_price", "stock", "is_active"},
		len(products), func(i int) []any {
			p := products[i]
			return []any{p.id, p.sku, p.name, p.category, p.unitPrice, p.stock, p.isActive}
		}); err != nil {
		return nil, err
	}
	res.Products = len(products)

	// ------------------------------------------------------------------
	orders, items, events := genOrders(rng, products)
	if err := copyRows(ctx, conn, "biz.orders",
		[]string{"id", "customer_id", "status", "total_amount", "currency", "channel", "note", "placed_at", "shipped_at", "delivered_at"},
		len(orders), func(i int) []any {
			o := orders[i]
			return []any{o.id, o.customerID, o.status, o.totalAmount, o.currency, o.channel, o.note, o.placedAt, o.shippedAt, o.deliveredAt}
		}); err != nil {
		return nil, err
	}
	res.Orders = len(orders)

	if err := copyRows(ctx, conn, "biz.order_items",
		[]string{"id", "order_id", "product_id", "quantity", "unit_price", "line_total"},
		len(items), func(i int) []any {
			it := items[i]
			return []any{it.id, it.orderID, it.productID, it.quantity, it.unitPrice, it.lineTotal}
		}); err != nil {
		return nil, err
	}
	res.OrderItems = len(items)

	if err := copyRows(ctx, conn, "biz.order_events",
		[]string{"id", "order_id", "event_type", "payload", "created_at"},
		len(events), func(i int) []any {
			e := events[i]
			return []any{e.id, e.orderID, e.eventType, e.payload, e.createdAt}
		}); err != nil {
		return nil, err
	}
	res.OrderEvents = len(events)

	// ------------------------------------------------------------------
	tickets, tmsgs := genTickets(rng, len(orders))
	if err := copyRows(ctx, conn, "biz.tickets",
		[]string{"id", "customer_id", "order_id", "subject", "body", "status", "priority", "assignee", "created_at", "updated_at", "resolved_at"},
		len(tickets), func(i int) []any {
			t := tickets[i]
			return []any{t.id, t.customerID, t.orderID, t.subject, t.body, t.status, t.priority, t.assignee, t.createdAt, t.updatedAt, t.resolvedAt}
		}); err != nil {
		return nil, err
	}
	res.Tickets = len(tickets)

	if err := copyRows(ctx, conn, "biz.ticket_messages",
		[]string{"id", "ticket_id", "author", "body", "created_at"},
		len(tmsgs), func(i int) []any {
			m := tmsgs[i]
			return []any{m.id, m.ticketID, m.author, m.body, m.createdAt}
		}); err != nil {
		return nil, err
	}
	res.TicketMsgs = len(tmsgs)

	// ------------------------------------------------------------------
	invoices, payments, refunds := genInvoices(rng, orders)
	if err := copyRows(ctx, conn, "biz.invoices",
		[]string{"id", "order_id", "invoice_number", "amount", "tax_amount", "status", "issued_at", "due_at", "paid_at"},
		len(invoices), func(i int) []any {
			v := invoices[i]
			return []any{v.id, v.orderID, v.number, v.amount, v.tax, v.status, v.issuedAt, v.dueAt, v.paidAt}
		}); err != nil {
		return nil, err
	}
	res.Invoices = len(invoices)

	if err := copyRows(ctx, conn, "biz.payments",
		[]string{"id", "invoice_id", "amount", "method", "status", "created_at"},
		len(payments), func(i int) []any {
			p := payments[i]
			return []any{p.id, p.invoiceID, p.amount, p.method, p.status, p.createdAt}
		}); err != nil {
		return nil, err
	}
	res.Payments = len(payments)

	if err := copyRows(ctx, conn, "biz.refunds",
		[]string{"id", "order_id", "amount", "reason", "created_at"},
		len(refunds), func(i int) []any {
			r := refunds[i]
			return []any{r.id, r.orderID, r.amount, r.reason, r.createdAt}
		}); err != nil {
		return nil, err
	}
	res.Refunds = len(refunds)

	// ------------------------------------------------------------------
	// Indexes and sequence resync (COPY bypasses serial defaults).
	if _, err := conn.Exec(ctx, biz.Indexes); err != nil {
		return nil, fmt.Errorf("seed: create indexes: %w", err)
	}
	seqs := map[string]int{
		"biz.customers_id_seq":       len(customers),
		"biz.products_id_seq":        len(products),
		"biz.orders_id_seq":          len(orders),
		"biz.order_items_id_seq":     len(items),
		"biz.order_events_id_seq":    len(events),
		"biz.tickets_id_seq":         len(tickets),
		"biz.ticket_messages_id_seq": len(tmsgs),
		"biz.invoices_id_seq":        len(invoices),
		"biz.payments_id_seq":        len(payments),
		"biz.refunds_id_seq":         len(refunds),
	}
	for seq, max := range seqs {
		if _, err := conn.Exec(ctx, "SELECT setval($1, $2)", seq, max); err != nil {
			return nil, fmt.Errorf("seed: setval %s: %w", seq, err)
		}
	}

	res.Duration = time.Since(started)
	return res, nil
}

// copyRows bulk-loads rows built by the callback via COPY.
func copyRows(ctx context.Context, conn *pgxpool.Conn, table string, columns []string, n int, row func(i int) []any) error {
	rows := make([][]any, n)
	for i := range rows {
		rows[i] = row(i)
	}
	nCopied, err := conn.Conn().CopyFrom(ctx, pgx.Identifier{schemaOf(table), tableOf(table)}, columns, pgx.CopyFromRows(rows))
	if err != nil {
		return fmt.Errorf("seed: copy into %s: %w", table, err)
	}
	if int(nCopied) != n {
		return fmt.Errorf("seed: copy into %s: %d rows, want %d", table, nCopied, n)
	}
	return nil
}

func schemaOf(table string) string {
	for i := 0; i < len(table); i++ {
		if table[i] == '.' {
			return table[:i]
		}
	}
	return "public"
}

func tableOf(table string) string {
	for i := 0; i < len(table); i++ {
		if table[i] == '.' {
			return table[i+1:]
		}
	}
	return table
}
