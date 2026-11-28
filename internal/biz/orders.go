package biz

import (
	"context"
	"fmt"
	"strings"
	"time"
)

// OrderStatuses lists the valid order statuses.
var OrderStatuses = []string{"pending", "paid", "shipped", "delivered", "cancelled", "refunded"}

// round2 keeps money values to two decimals.
func round2(v float64) float64 { return float64(int64(v*100+0.5)) / 100 }

// ListOrdersParams filters the order list.
type ListOrdersParams struct {
	Status       string
	CustomerID   int64
	PlacedAfter  *time.Time
	PlacedBefore *time.Time
	Limit        int
	Offset       int
}

func (p ListOrdersParams) validateStatus() error {
	if p.Status == "" {
		return nil
	}
	for _, s := range OrderStatuses {
		if s == p.Status {
			return nil
		}
	}
	return fmt.Errorf("invalid status %q: use one of %s", p.Status, strings.Join(OrderStatuses, ", "))
}

const orderCols = `o.id, o.customer_id, o.status, o.total_amount, o.currency, o.channel,
	o.note, o.placed_at, o.shipped_at, o.delivered_at,
	(c.first_name || ' ' || c.last_name) AS customer_name`

// ListOrders returns a page of orders (with customer names) and the total.
func (s *Store) ListOrders(ctx context.Context, p ListOrdersParams) ([]Order, int, error) {
	if err := p.validateStatus(); err != nil {
		return nil, 0, err
	}
	w := &whereBuilder{}
	if p.Status != "" {
		w.add("o.status = $%d", p.Status)
	}
	if p.CustomerID != 0 {
		w.add("o.customer_id = $%d", p.CustomerID)
	}
	if p.PlacedAfter != nil {
		w.add("o.placed_at >= $%d", *p.PlacedAfter)
	}
	if p.PlacedBefore != nil {
		w.add("o.placed_at < $%d", *p.PlacedBefore)
	}

	var total int
	if err := s.DB.GetContext(ctx, &total,
		"SELECT count(*) FROM biz.orders o"+w.sql(), w.args...); err != nil {
		return nil, 0, fmt.Errorf("count orders: %w", err)
	}

	var out []Order
	q := "SELECT " + orderCols + " FROM biz.orders o JOIN biz.customers c ON c.id = o.customer_id" +
		w.sql() + fmt.Sprintf(" ORDER BY o.placed_at DESC, o.id DESC LIMIT $%d OFFSET $%d", len(w.args)+1, len(w.args)+2)
	if err := s.DB.SelectContext(ctx, &out, q, append(w.args, p.Limit, p.Offset)...); err != nil {
		return nil, 0, fmt.Errorf("list orders: %w", err)
	}
	return out, total, nil
}

// SearchOrders matches order note, customer name or id.
func (s *Store) SearchOrders(ctx context.Context, query string, status string, limit int) ([]Order, error) {
	if err := (ListOrdersParams{Status: status}).validateStatus(); err != nil {
		return nil, err
	}
	pattern := "%" + query + "%"
	clauses := []string{
		"(o.note ILIKE $1 OR (c.first_name || ' ' || c.last_name) ILIKE $1 OR o.customer_id::text = $1)",
	}
	args := []any{pattern}
	if status != "" {
		args = append(args, status)
		clauses = append(clauses, fmt.Sprintf("o.status = $%d", len(args)))
	}
	args = append(args, limit)
	q := "SELECT " + orderCols + " FROM biz.orders o JOIN biz.customers c ON c.id = o.customer_id WHERE " +
		strings.Join(clauses, " AND ") +
		fmt.Sprintf(" ORDER BY o.placed_at DESC, o.id DESC LIMIT $%d", len(args))

	var out []Order
	if err := s.DB.SelectContext(ctx, &out, q, args...); err != nil {
		return nil, fmt.Errorf("search orders: %w", err)
	}
	return out, nil
}

// OrderDetail is an order with its items and customer.
type OrderDetail struct {
	Order    Order       `json:"order" jsonschema:"the order itself"`
	Items    []OrderItem `json:"items" jsonschema:"order line items"`
	Customer Customer    `json:"customer" jsonschema:"customer who placed the order"`
}

// GetOrder returns an order with items and customer.
func (s *Store) GetOrder(ctx context.Context, id int64) (*OrderDetail, error) {
	var d OrderDetail
	err := s.DB.QueryRowxContext(ctx, `
		SELECT o.id AS "order.id", o.customer_id AS "order.customer_id", o.status AS "order.status",
		       o.total_amount AS "order.total_amount", o.currency AS "order.currency", o.channel AS "order.channel",
		       o.note AS "order.note", o.placed_at AS "order.placed_at", o.shipped_at AS "order.shipped_at",
		       o.delivered_at AS "order.delivered_at", (c.first_name || ' ' || c.last_name) AS "order.customer_name",
		       c.id AS "customer.id", c.first_name AS "customer.first_name", c.last_name AS "customer.last_name",
		       c.email AS "customer.email", c.phone AS "customer.phone", c.city AS "customer.city",
		       c.country AS "customer.country", c.segment AS "customer.segment",
		       c.is_active AS "customer.is_active", c.created_at AS "customer.created_at"
		FROM biz.orders o JOIN biz.customers c ON c.id = o.customer_id
		WHERE o.id = $1`, id).StructScan(&d)
	if err != nil {
		return nil, wrapNotFound("get order", err)
	}
	items, err := s.orderItems(ctx, id)
	if err != nil {
		return nil, err
	}
	d.Items = items
	return &d, nil
}

func (s *Store) orderItems(ctx context.Context, orderID int64) ([]OrderItem, error) {
	var items []OrderItem
	err := s.DB.SelectContext(ctx, &items, `
		SELECT i.id, i.order_id, i.product_id, i.quantity, i.unit_price, i.line_total,
		       p.name AS product_name, p.sku AS sku
		FROM biz.order_items i JOIN biz.products p ON p.id = i.product_id
		WHERE i.order_id = $1 ORDER BY i.id`, orderID)
	if err != nil {
		return nil, fmt.Errorf("get order items: %w", err)
	}
	return items, nil
}

// ListOrderEvents returns the event timeline of an order (can be large).
func (s *Store) ListOrderEvents(ctx context.Context, orderID int64, limit int) ([]OrderEvent, int, error) {
	var total int
	if err := s.DB.GetContext(ctx, &total,
		"SELECT count(*) FROM biz.order_events WHERE order_id = $1", orderID); err != nil {
		return nil, 0, fmt.Errorf("count order events: %w", err)
	}
	if total == 0 {
		return nil, 0, ErrNotFound
	}
	var out []OrderEvent
	err := s.DB.SelectContext(ctx, &out, `
		SELECT id, order_id, event_type, payload, created_at
		FROM biz.order_events WHERE order_id = $1
		ORDER BY created_at, id LIMIT $2`, orderID, limit)
	if err != nil {
		return nil, 0, fmt.Errorf("list order events: %w", err)
	}
	return out, total, nil
}

// OrdersStats aggregates orders matching the filters.
type OrdersStats struct {
	Count       int            `json:"count" jsonschema:"number of matching orders"`
	Revenue     float64        `json:"revenue" jsonschema:"total revenue of non-cancelled matching orders"`
	AvgOrder    float64        `json:"avg_order_value" jsonschema:"average order value"`
	ByStatus    map[string]int `json:"by_status" jsonschema:"matching order count per status"`
	FirstPlaced NullTime       `json:"first_placed_at,omitempty" jsonschema:"earliest matching placement, null if none"`
	LastPlaced  NullTime       `json:"last_placed_at,omitempty" jsonschema:"latest matching placement, null if none"`
}

// OrdersStatsParams filters the aggregation.
type OrdersStatsParams struct {
	Status       string
	PlacedAfter  *time.Time
	PlacedBefore *time.Time
}

// Stats computes order aggregates.
func (s *Store) Stats(ctx context.Context, p OrdersStatsParams) (*OrdersStats, error) {
	if err := (ListOrdersParams{Status: p.Status}).validateStatus(); err != nil {
		return nil, err
	}
	w := &whereBuilder{}
	if p.Status != "" {
		w.add("status = $%d", p.Status)
	}
	if p.PlacedAfter != nil {
		w.add("placed_at >= $%d", *p.PlacedAfter)
	}
	if p.PlacedBefore != nil {
		w.add("placed_at < $%d", *p.PlacedBefore)
	}

	type row struct {
		Count       int        `db:"count"`
		Revenue     *float64   `db:"revenue"`
		Avg         *float64   `db:"avg_value"`
		FirstPlaced *time.Time `db:"first_placed"`
		LastPlaced  *time.Time `db:"last_placed"`
	}
	var r row
	q := `SELECT count(*) AS count,
		sum(total_amount) FILTER (WHERE status <> 'cancelled') AS revenue,
		avg(total_amount) FILTER (WHERE status <> 'cancelled') AS avg_value,
		min(placed_at) AS first_placed, max(placed_at) AS last_placed
		FROM biz.orders` + w.sql()
	if err := s.DB.GetContext(ctx, &r, q, w.args...); err != nil {
		return nil, fmt.Errorf("orders stats: %w", err)
	}

	out := &OrdersStats{Count: r.Count, ByStatus: map[string]int{}}
	if r.Revenue != nil {
		out.Revenue = *r.Revenue
	}
	if r.Avg != nil {
		out.AvgOrder = *r.Avg
	}
	if r.FirstPlaced != nil {
		out.FirstPlaced = NullTime{T: *r.FirstPlaced, Valid: true}
	}
	if r.LastPlaced != nil {
		out.LastPlaced = NullTime{T: *r.LastPlaced, Valid: true}
	}

	// Per-status counts.
	type bs struct {
		Status string `db:"status"`
		N      int    `db:"n"`
	}
	var rows []bs
	q2 := "SELECT status, count(*) AS n FROM biz.orders" + w.sql() + " GROUP BY status"
	if err := s.DB.SelectContext(ctx, &rows, q2, w.args...); err != nil {
		return nil, fmt.Errorf("orders stats by status: %w", err)
	}
	for _, b := range rows {
		out.ByStatus[b.Status] = b.N
	}
	return out, nil
}

// MonthRevenue is one month of revenue.
type MonthRevenue struct {
	Month   string  `json:"month" jsonschema:"month as YYYY-MM"`
	Orders  int     `json:"orders" jsonschema:"number of non-cancelled orders"`
	Revenue float64 `json:"revenue" jsonschema:"revenue of non-cancelled orders"`
}

// RevenueByMonth aggregates the last N months.
func (s *Store) RevenueByMonth(ctx context.Context, months int) ([]MonthRevenue, error) {
	var out []MonthRevenue
	err := s.DB.SelectContext(ctx, &out, `
		SELECT to_char(date_trunc('month', placed_at), 'YYYY-MM') AS month,
		       count(*) AS orders,
		       coalesce(sum(total_amount) FILTER (WHERE status <> 'cancelled'), 0) AS revenue
		FROM biz.orders
		WHERE placed_at >= date_trunc('month', now()) - make_interval(months => $1 - 1)
		GROUP BY 1 ORDER BY 1`, months)
	if err != nil {
		return nil, fmt.Errorf("revenue by month: %w", err)
	}
	return out, nil
}

// DayRevenue is one day of revenue.
type DayRevenue struct {
	Day     string  `json:"day" jsonschema:"day as YYYY-MM-DD"`
	Orders  int     `json:"orders" jsonschema:"number of non-cancelled orders"`
	Revenue float64 `json:"revenue" jsonschema:"revenue of non-cancelled orders"`
}

// DailyRevenue aggregates the last N days.
func (s *Store) DailyRevenue(ctx context.Context, days int) ([]DayRevenue, error) {
	var out []DayRevenue
	err := s.DB.SelectContext(ctx, &out, `
		SELECT to_char(date_trunc('day', placed_at), 'YYYY-MM-DD') AS day,
		       count(*) AS orders,
		       coalesce(sum(total_amount) FILTER (WHERE status <> 'cancelled'), 0) AS revenue
		FROM biz.orders
		WHERE placed_at >= date_trunc('day', now()) - make_interval(days => $1 - 1)
		GROUP BY 1 ORDER BY 1`, days)
	if err != nil {
		return nil, fmt.Errorf("daily revenue: %w", err)
	}
	return out, nil
}

// TopCustomer is a customer revenue ranking entry.
type TopCustomer struct {
	CustomerID   int64   `db:"customer_id" json:"customer_id" jsonschema:"customer id"`
	CustomerName string  `db:"customer_name" json:"customer_name" jsonschema:"customer full name"`
	Segment      string  `db:"segment" json:"segment" jsonschema:"customer segment"`
	Orders       int     `db:"orders" json:"orders" jsonschema:"number of non-cancelled orders"`
	Revenue      float64 `db:"revenue" json:"revenue" jsonschema:"total revenue"`
}

// TopCustomers ranks customers by revenue since the given time.
func (s *Store) TopCustomers(ctx context.Context, limit int, placedAfter *time.Time) ([]TopCustomer, error) {
	var out []TopCustomer
	q := `
		SELECT o.customer_id, (c.first_name || ' ' || c.last_name) AS customer_name,
		       c.segment, count(*) AS orders, sum(o.total_amount) AS revenue
		FROM biz.orders o JOIN biz.customers c ON c.id = o.customer_id
		WHERE o.status <> 'cancelled' AND ($1::timestamptz IS NULL OR o.placed_at >= $1)
		GROUP BY o.customer_id, c.first_name, c.last_name, c.segment
		ORDER BY revenue DESC
		LIMIT $2`
	var since any
	if placedAfter != nil {
		since = *placedAfter
	}
	if err := s.DB.SelectContext(ctx, &out, q, since, limit); err != nil {
		return nil, fmt.Errorf("top customers: %w", err)
	}
	return out, nil
}

// ApplyOrderDiscount reduces an order total by a percentage.
// Returns the updated order.
func (s *Store) ApplyOrderDiscount(ctx context.Context, orderID int64, percent int, note string) (*Order, error) {
	if percent < 1 || percent > 100 {
		return nil, fmt.Errorf("percent must be between 1 and 100")
	}
	tx, err := s.DB.BeginTxx(ctx, nil)
	if err != nil {
		return nil, fmt.Errorf("begin tx: %w", err)
	}
	defer func() { _ = tx.Rollback() }()

	var o Order
	err = tx.GetContext(ctx, &o, `
		SELECT id, customer_id, status, total_amount, currency, channel, note, placed_at, shipped_at, delivered_at
		FROM biz.orders WHERE id = $1 FOR UPDATE`, orderID)
	if err != nil {
		return nil, wrapNotFound("apply discount: get order", err)
	}
	if o.Status == "cancelled" || o.Status == "refunded" {
		return nil, fmt.Errorf("order %d is %s: cannot apply a discount", orderID, o.Status)
	}
	newTotal := round2(o.TotalAmount * float64(100-percent) / 100)
	if _, err := tx.ExecContext(ctx,
		"UPDATE biz.orders SET total_amount = $1 WHERE id = $2", newTotal, orderID); err != nil {
		return nil, fmt.Errorf("apply discount: update: %w", err)
	}
	if _, err := tx.ExecContext(ctx, `
		INSERT INTO biz.order_events (order_id, event_type, payload, created_at)
		VALUES ($1, 'note_added', $2, now())`, orderID, JSONB{
		"kind":     "discount",
		"percent":  percent,
		"oldTotal": o.TotalAmount,
		"newTotal": newTotal,
		"note":     note,
	}); err != nil {
		return nil, fmt.Errorf("apply discount: event: %w", err)
	}
	if err := tx.Commit(); err != nil {
		return nil, fmt.Errorf("apply discount: commit: %w", err)
	}

	var updated Order
	err = s.DB.GetContext(ctx, &updated, `
		SELECT o.id, o.customer_id, o.status, o.total_amount, o.currency, o.channel, o.note,
		       o.placed_at, o.shipped_at, o.delivered_at,
		       (c.first_name || ' ' || c.last_name) AS customer_name
		FROM biz.orders o JOIN biz.customers c ON c.id = o.customer_id
		WHERE o.id = $1`, orderID)
	if err != nil {
		return nil, wrapNotFound("apply discount: reload", err)
	}
	return &updated, nil
}

// CancelOrder cancels a pending or paid order and voids its open invoice.
func (s *Store) CancelOrder(ctx context.Context, orderID int64, reason string) (*Order, error) {
	if reason == "" {
		return nil, fmt.Errorf("a cancellation reason is required")
	}
	tx, err := s.DB.BeginTxx(ctx, nil)
	if err != nil {
		return nil, fmt.Errorf("begin tx: %w", err)
	}
	defer func() { _ = tx.Rollback() }()

	var o Order
	err = tx.GetContext(ctx, &o, `
		SELECT id, customer_id, status, total_amount, currency, channel, note, placed_at, shipped_at, delivered_at
		FROM biz.orders WHERE id = $1 FOR UPDATE`, orderID)
	if err != nil {
		return nil, wrapNotFound("cancel order: get order", err)
	}
	switch o.Status {
	case "pending", "paid":
	default:
		return nil, fmt.Errorf("order %d is %s: only pending or paid orders can be cancelled", orderID, o.Status)
	}

	if _, err := tx.ExecContext(ctx, `
		UPDATE biz.orders SET status = 'cancelled' WHERE id = $1`, orderID); err != nil {
		return nil, fmt.Errorf("cancel order: update: %w", err)
	}
	if _, err := tx.ExecContext(ctx, `
		UPDATE biz.invoices SET status = 'void'
		WHERE order_id = $1 AND status IN ('draft', 'issued', 'overdue')`, orderID); err != nil {
		return nil, fmt.Errorf("cancel order: void invoice: %w", err)
	}
	if _, err := tx.ExecContext(ctx, `
		INSERT INTO biz.order_events (order_id, event_type, payload, created_at)
		VALUES ($1, 'cancelled', $2, now())`, orderID, JSONB{"reason": reason}); err != nil {
		return nil, fmt.Errorf("cancel order: event: %w", err)
	}
	if err := tx.Commit(); err != nil {
		return nil, fmt.Errorf("cancel order: commit: %w", err)
	}

	var updated Order
	err = s.DB.GetContext(ctx, &updated, `
		SELECT o.id, o.customer_id, o.status, o.total_amount, o.currency, o.channel, o.note,
		       o.placed_at, o.shipped_at, o.delivered_at,
		       (c.first_name || ' ' || c.last_name) AS customer_name
		FROM biz.orders o JOIN biz.customers c ON c.id = o.customer_id
		WHERE o.id = $1`, orderID)
	if err != nil {
		return nil, wrapNotFound("cancel order: reload", err)
	}
	return &updated, nil
}
