// Package biz owns the demonstration business database (schema "biz"):
// row types, queries and write operations used by the MCP demo servers.
package biz

import (
	"database/sql"
	"database/sql/driver"
	"encoding/json"
	"fmt"
	"time"
)

// Customer is a demo CRM customer.
type Customer struct {
	ID        int64     `db:"id" json:"id" jsonschema:"customer id"`
	FirstName string    `db:"first_name" json:"first_name" jsonschema:"customer first name"`
	LastName  string    `db:"last_name" json:"last_name" jsonschema:"customer last name"`
	Email     string    `db:"email" json:"email" jsonschema:"customer email address"`
	Phone     string    `db:"phone" json:"phone" jsonschema:"customer phone number"`
	City      string    `db:"city" json:"city" jsonschema:"customer city"`
	Country   string    `db:"country" json:"country" jsonschema:"customer country code"`
	Segment   string    `db:"segment" json:"segment" jsonschema:"customer segment: retail, business or vip"`
	IsActive  bool      `db:"is_active" json:"is_active" jsonschema:"whether the customer is active"`
	CreatedAt time.Time `db:"created_at" json:"created_at" jsonschema:"customer creation timestamp"`
}

// Product is a demo catalog product.
type Product struct {
	ID        int64   `db:"id" json:"id" jsonschema:"product id"`
	SKU       string  `db:"sku" json:"sku" jsonschema:"product stock keeping unit"`
	Name      string  `db:"name" json:"name" jsonschema:"product name"`
	Category  string  `db:"category" json:"category" jsonschema:"product category"`
	UnitPrice float64 `db:"unit_price" json:"unit_price" jsonschema:"unit price in EUR"`
	Stock     int     `db:"stock" json:"stock" jsonschema:"units in stock"`
	IsActive  bool    `db:"is_active" json:"is_active" jsonschema:"whether the product is sellable"`
}

// Order is a customer order.
type Order struct {
	ID          int64     `db:"id" json:"id" jsonschema:"order id"`
	CustomerID  int64     `db:"customer_id" json:"customer_id" jsonschema:"customer id"`
	Customer    string    `db:"customer_name" json:"customer_name,omitempty" jsonschema:"customer full name, present when joined"`
	Status      string    `db:"status" json:"status" jsonschema:"pending, paid, shipped, delivered, cancelled or refunded"`
	TotalAmount float64   `db:"total_amount" json:"total_amount" jsonschema:"order total amount"`
	Currency    string    `db:"currency" json:"currency" jsonschema:"order currency (EUR)"`
	Channel     string    `db:"channel" json:"channel" jsonschema:"sales channel: web, store, phone or partner"`
	Note        string    `db:"note" json:"note,omitempty" jsonschema:"free-form order note"`
	PlacedAt    time.Time `db:"placed_at" json:"placed_at" jsonschema:"order placement timestamp"`
	ShippedAt   NullTime  `db:"shipped_at" json:"shipped_at,omitempty" jsonschema:"shipment timestamp, null if not shipped"`
	DeliveredAt NullTime  `db:"delivered_at" json:"delivered_at,omitempty" jsonschema:"delivery timestamp, null if not delivered"`
}

// OrderItem is a product line within an order.
type OrderItem struct {
	ID        int64   `db:"id" json:"id" jsonschema:"order item id"`
	OrderID   int64   `db:"order_id" json:"order_id" jsonschema:"parent order id"`
	ProductID int64   `db:"product_id" json:"product_id" jsonschema:"product id"`
	Product   string  `db:"product_name" json:"product_name,omitempty" jsonschema:"product name, present when joined"`
	SKU       string  `db:"sku" json:"sku,omitempty" jsonschema:"product sku, present when joined"`
	Quantity  int     `db:"quantity" json:"quantity" jsonschema:"ordered quantity"`
	UnitPrice float64 `db:"unit_price" json:"unit_price" jsonschema:"unit price at purchase time"`
	LineTotal float64 `db:"line_total" json:"line_total" jsonschema:"line total (quantity x unit price)"`
}

// OrderEvent is an audit entry in an order's timeline.
type OrderEvent struct {
	ID        int64     `db:"id" json:"id" jsonschema:"event id"`
	OrderID   int64     `db:"order_id" json:"order_id" jsonschema:"parent order id"`
	EventType string    `db:"event_type" json:"event_type" jsonschema:"created, payment_captured, fulfillment_started, shipped, delivered, cancelled, refund_issued or note_added"`
	Payload   JSONB     `db:"payload" json:"payload" jsonschema:"event details"`
	CreatedAt time.Time `db:"created_at" json:"created_at" jsonschema:"event timestamp"`
}

// Ticket is a customer support ticket.
type Ticket struct {
	ID         int64     `db:"id" json:"id" jsonschema:"ticket id"`
	CustomerID int64     `db:"customer_id" json:"customer_id" jsonschema:"customer id"`
	Customer   string    `db:"customer_name" json:"customer_name,omitempty" jsonschema:"customer full name, present when joined"`
	OrderID    NullID    `db:"order_id" json:"order_id,omitempty" jsonschema:"related order id, null for general tickets"`
	Subject    string    `db:"subject" json:"subject" jsonschema:"ticket subject"`
	Body       string    `db:"body" json:"body" jsonschema:"ticket opening body"`
	Status     string    `db:"status" json:"status" jsonschema:"open, pending, resolved or closed"`
	Priority   string    `db:"priority" json:"priority" jsonschema:"low, normal, high or urgent"`
	Assignee   string    `db:"assignee" json:"assignee" jsonschema:"support agent handling the ticket"`
	CreatedAt  time.Time `db:"created_at" json:"created_at" jsonschema:"ticket creation timestamp"`
	UpdatedAt  time.Time `db:"updated_at" json:"updated_at" jsonschema:"last update timestamp"`
	ResolvedAt NullTime  `db:"resolved_at" json:"resolved_at,omitempty" jsonschema:"resolution timestamp, null if open"`
}

// TicketMessage is a message in a support conversation.
type TicketMessage struct {
	ID        int64     `db:"id" json:"id" jsonschema:"message id"`
	TicketID  int64     `db:"ticket_id" json:"ticket_id" jsonschema:"parent ticket id"`
	Author    string    `db:"author" json:"author" jsonschema:"customer, agent or system"`
	Body      string    `db:"body" json:"body" jsonschema:"message body"`
	CreatedAt time.Time `db:"created_at" json:"created_at" jsonschema:"message timestamp"`
}

// Invoice is issued for paid and beyond orders.
type Invoice struct {
	ID            int64     `db:"id" json:"id" jsonschema:"invoice id"`
	OrderID       int64     `db:"order_id" json:"order_id" jsonschema:"related order id"`
	InvoiceNumber string    `db:"invoice_number" json:"invoice_number" jsonschema:"human-readable invoice number"`
	Amount        float64   `db:"amount" json:"amount" jsonschema:"invoice amount excluding tax"`
	TaxAmount     float64   `db:"tax_amount" json:"tax_amount" jsonschema:"invoice tax amount"`
	Status        string    `db:"status" json:"status" jsonschema:"draft, issued, paid, overdue or void"`
	IssuedAt      time.Time `db:"issued_at" json:"issued_at" jsonschema:"issue timestamp"`
	DueAt         time.Time `db:"due_at" json:"due_at" jsonschema:"payment due timestamp"`
	PaidAt        NullTime  `db:"paid_at" json:"paid_at,omitempty" jsonschema:"payment timestamp, null if unpaid"`
}

// Payment is a payment attempt against an invoice.
type Payment struct {
	ID        int64     `db:"id" json:"id" jsonschema:"payment id"`
	InvoiceID int64     `db:"invoice_id" json:"invoice_id" jsonschema:"related invoice id"`
	Amount    float64   `db:"amount" json:"amount" jsonschema:"payment amount"`
	Method    string    `db:"method" json:"method" jsonschema:"card, transfer or wallet"`
	Status    string    `db:"status" json:"status" jsonschema:"succeeded, failed or refunded"`
	CreatedAt time.Time `db:"created_at" json:"created_at" jsonschema:"payment timestamp"`
}

// Refund records a refund on an order.
type Refund struct {
	ID        int64     `db:"id" json:"id" jsonschema:"refund id"`
	OrderID   int64     `db:"order_id" json:"order_id" jsonschema:"related order id"`
	Amount    float64   `db:"amount" json:"amount" jsonschema:"refunded amount"`
	Reason    string    `db:"reason" json:"reason" jsonschema:"refund reason"`
	CreatedAt time.Time `db:"created_at" json:"created_at" jsonschema:"refund timestamp"`
}

// EmailSent records a simulated outbound email.
type EmailSent struct {
	ID      int64     `db:"id" json:"id" jsonschema:"email id"`
	To      string    `db:"to_addr" json:"to" jsonschema:"recipient address"`
	Subject string    `db:"subject" json:"subject" jsonschema:"email subject"`
	Body    string    `db:"body" json:"body" jsonschema:"email body"`
	SentAt  time.Time `db:"sent_at" json:"sent_at" jsonschema:"send timestamp"`
}

// NullTime is a nullable timestamp marshaling to JSON null.
type NullTime struct {
	T     time.Time
	Valid bool
}

// Scan implements sql.Scanner.
func (n *NullTime) Scan(src any) error {
	if src == nil {
		n.Valid = false
		return nil
	}
	switch v := src.(type) {
	case time.Time:
		n.T, n.Valid = v, true
		return nil
	case []byte:
		return n.scanString(string(v))
	case string:
		return n.scanString(v)
	default:
		return fmt.Errorf("NullTime.Scan: unsupported source type %T", src)
	}
}

func (n *NullTime) scanString(s string) error {
	t, err := time.Parse(time.RFC3339, s)
	if err != nil {
		return fmt.Errorf("NullTime.Scan: %w", err)
	}
	n.T, n.Valid = t, true
	return nil
}

// MarshalJSON renders null when invalid.
func (n NullTime) MarshalJSON() ([]byte, error) {
	if !n.Valid {
		return []byte("null"), nil
	}
	return json.Marshal(n.T)
}

// Value implements driver.Valuer.
func (n NullTime) Value() (driver.Value, error) {
	if !n.Valid {
		return nil, nil
	}
	return n.T, nil
}

// NullID is a nullable int64 marshaling to JSON null.
type NullID struct {
	V     int64
	Valid bool
}

// Scan implements sql.Scanner.
func (n *NullID) Scan(src any) error {
	if src == nil {
		n.Valid = false
		return nil
	}
	switch v := src.(type) {
	case int64:
		n.V, n.Valid = v, true
		return nil
	case []byte:
		return n.scanString(string(v))
	case string:
		return n.scanString(v)
	case float64:
		n.V, n.Valid = int64(v), true
		return nil
	default:
		return fmt.Errorf("NullID.Scan: unsupported source type %T", src)
	}
}

func (n *NullID) scanString(s string) error {
	var v int64
	if _, err := fmt.Sscanf(s, "%d", &v); err != nil {
		return fmt.Errorf("NullID.Scan: %w", err)
	}
	n.V, n.Valid = v, true
	return nil
}

// MarshalJSON renders null when invalid.
func (n NullID) MarshalJSON() ([]byte, error) {
	if !n.Valid {
		return []byte("null"), nil
	}
	return json.Marshal(n.V)
}

// Value implements driver.Valuer.
func (n NullID) Value() (driver.Value, error) {
	if !n.Valid {
		return nil, nil
	}
	return n.V, nil
}

// JSONB is a jsonb object column.
type JSONB map[string]any

// Scan implements sql.Scanner.
func (j *JSONB) Scan(src any) error {
	switch v := src.(type) {
	case nil:
		*j = JSONB{}
		return nil
	case []byte:
		return json.Unmarshal(v, j)
	case string:
		return json.Unmarshal([]byte(v), j)
	default:
		return fmt.Errorf("JSONB.Scan: unsupported source type %T", src)
	}
}

// Value implements driver.Valuer.
func (j JSONB) Value() (driver.Value, error) {
	if j == nil {
		return []byte("{}"), nil
	}
	b, err := json.Marshal(map[string]any(j))
	if err != nil {
		return nil, err
	}
	return b, nil
}

// Compile-time interface checks.
var (
	_ sql.Scanner   = (*NullTime)(nil)
	_ driver.Valuer = NullTime{}
	_ sql.Scanner   = (*NullID)(nil)
	_ driver.Valuer = NullID{}
	_ sql.Scanner   = (*JSONB)(nil)
	_ driver.Valuer = JSONB(nil)
)
