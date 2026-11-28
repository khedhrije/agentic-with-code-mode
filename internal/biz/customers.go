package biz

import (
	"context"
	"fmt"
	"strings"
)

// CustomerStats aggregates a customer's activity.
type CustomerStats struct {
	CustomerID int64    `db:"customer_id" json:"customer_id" jsonschema:"customer id"`
	Orders     int      `db:"orders" json:"orders" jsonschema:"number of orders placed"`
	Revenue    float64  `db:"revenue" json:"revenue" jsonschema:"total revenue across orders"`
	LastOrder  NullTime `db:"last_order" json:"last_order,omitempty" jsonschema:"most recent order timestamp, null if none"`
}

// CustomerWithStats is a customer plus their activity.
type CustomerWithStats struct {
	Customer
	Orders    int      `db:"orders" json:"orders" jsonschema:"number of orders placed"`
	Revenue   float64  `db:"revenue" json:"revenue" jsonschema:"total revenue across orders"`
	LastOrder NullTime `db:"last_order" json:"last_order,omitempty" jsonschema:"most recent order timestamp, null if none"`
}

// ListCustomersParams filters the customer list.
type ListCustomersParams struct {
	Segment string
	Active  *bool
	Limit   int
	Offset  int
}

// ListCustomers returns a page of customers and the total count.
func (s *Store) ListCustomers(ctx context.Context, p ListCustomersParams) ([]Customer, int, error) {
	w := &whereBuilder{}
	switch strings.ToLower(p.Segment) {
	case "":
	case "retail", "business", "vip":
		w.add("segment = $%d", strings.ToLower(p.Segment))
	default:
		return nil, 0, fmt.Errorf("invalid segment %q: use retail, business or vip", p.Segment)
	}
	if p.Active != nil {
		w.add("is_active = $%d", *p.Active)
	}

	var total int
	if err := s.DB.GetContext(ctx, &total,
		"SELECT count(*) FROM biz.customers"+w.sql(), w.args...); err != nil {
		return nil, 0, fmt.Errorf("count customers: %w", err)
	}

	var out []Customer
	q := "SELECT id, first_name, last_name, email, phone, city, country, segment, is_active, created_at FROM biz.customers" +
		w.sql() + fmt.Sprintf(" ORDER BY id LIMIT $%d OFFSET $%d", len(w.args)+1, len(w.args)+2)
	if err := s.DB.SelectContext(ctx, &out, q, append(w.args, p.Limit, p.Offset)...); err != nil {
		return nil, 0, fmt.Errorf("list customers: %w", err)
	}
	return out, total, nil
}

// SearchCustomers matches name, email or city with ILIKE.
func (s *Store) SearchCustomers(ctx context.Context, query string, limit int) ([]Customer, error) {
	var out []Customer
	err := s.DB.SelectContext(ctx, &out, `
		SELECT id, first_name, last_name, email, phone, city, country, segment, is_active, created_at
		FROM biz.customers
		WHERE first_name ILIKE $1 OR last_name ILIKE $1 OR email ILIKE $1 OR city ILIKE $1
		ORDER BY id
		LIMIT $2`, "%"+query+"%", limit)
	if err != nil {
		return nil, fmt.Errorf("search customers: %w", err)
	}
	return out, nil
}

// GetCustomer returns a customer with their activity stats.
func (s *Store) GetCustomer(ctx context.Context, id int64) (*CustomerWithStats, error) {
	var c CustomerWithStats
	err := s.DB.QueryRowxContext(ctx, `
		SELECT c.id, c.first_name, c.last_name, c.email, c.phone, c.city, c.country,
		       c.segment, c.is_active, c.created_at,
		       coalesce(o.orders, 0) AS orders, coalesce(o.revenue, 0) AS revenue, o.last_order
		FROM biz.customers c
		LEFT JOIN (
			SELECT customer_id, count(*) AS orders, sum(total_amount) AS revenue,
			       max(placed_at) AS last_order
			FROM biz.orders WHERE status <> 'cancelled'
			GROUP BY customer_id
		) o ON o.customer_id = c.id
		WHERE c.id = $1`, id).
		StructScan(&c)
	if err != nil {
		return nil, wrapNotFound("get customer", err)
	}
	return &c, nil
}

// UpdateCustomerContact updates the email and/or phone of a customer.
// Empty fields are left untouched. Returns the updated customer.
func (s *Store) UpdateCustomerContact(ctx context.Context, id int64, email, phone string) (*Customer, error) {
	if email == "" && phone == "" {
		return nil, fmt.Errorf("nothing to update: provide email or phone")
	}
	w := &whereBuilder{}
	if email != "" {
		w.add("email = $%d", email)
	}
	if phone != "" {
		w.add("phone = $%d", phone)
	}
	q := "UPDATE biz.customers SET " + strings.Join(w.clauses, ", ") +
		fmt.Sprintf(" WHERE id = $%d", len(w.args)+1) +
		" RETURNING id, first_name, last_name, email, phone, city, country, segment, is_active, created_at"
	args := append(w.args, id)

	var c Customer
	if err := s.DB.GetContext(ctx, &c, q, args...); err != nil {
		return nil, wrapNotFound("update customer contact", err)
	}
	return &c, nil
}
