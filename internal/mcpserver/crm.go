package mcpserver

import (
	"context"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/codemode/codemode/internal/biz"
)

// registerCRM installs the ~26 CRM tools (reads + writes).
func registerCRM(server *mcp.Server, st *biz.Store) error {
	ts := &toolSet{srv: server, st: st}
	// ------------------------------------------------------------------
	// Customers
	// ------------------------------------------------------------------
	type listCustomersIn struct {
		Segment string `json:"segment,omitempty" jsonschema:"filter by segment: retail, business or vip"`
		Active  *bool  `json:"active,omitempty" jsonschema:"filter by active flag"`
		Limit   int    `json:"limit,omitempty" jsonschema:"page size (default 20, max 200)"`
		Offset  int    `json:"offset,omitempty" jsonschema:"page offset (default 0)"`
	}
	type listOut[T any] struct {
		Items  []T `json:"items" jsonschema:"page items"`
		Total  int `json:"total" jsonschema:"total matching rows"`
		Limit  int `json:"limit" jsonschema:"page size used"`
		Offset int `json:"offset" jsonschema:"page offset used"`
	}
	addTool(ts, &mcp.Tool{
		Name:        "list_customers",
		Description: "List customers with paging. Prefer search_customers when looking for specific people; get_customer for one profile.",
		Annotations: readOnly(),
	}, func(ctx context.Context, _ *mcp.CallToolRequest, in listCustomersIn) (*mcp.CallToolResult, listOut[biz.Customer], error) {
		limit, offset := clampLimit(in.Limit, 20, 200), clampOffset(in.Offset)
		items, total, err := st.ListCustomers(ctx, biz.ListCustomersParams{
			Segment: in.Segment, Active: in.Active, Limit: limit, Offset: offset,
		})
		if err != nil {
			return toolErr(err), listOut[biz.Customer]{}, nil
		}
		return nil, listOut[biz.Customer]{Items: items, Total: total, Limit: limit, Offset: offset}, nil
	})

	type searchIn struct {
		Query string `json:"query" jsonschema:"search text matched against name, email or city"`
		Limit int    `json:"limit,omitempty" jsonschema:"maximum results (default 20, max 100)"`
	}
	addTool(ts, &mcp.Tool{
		Name:        "search_customers",
		Description: "Search customers by name, email or city (case-insensitive substring).",
		Annotations: readOnly(),
	}, func(ctx context.Context, _ *mcp.CallToolRequest, in searchIn) (*mcp.CallToolResult, listOut[biz.Customer], error) {
		if in.Query == "" {
			return toolErr(errEmptyQuery()), listOut[biz.Customer]{}, nil
		}
		items, err := st.SearchCustomers(ctx, in.Query, clampLimit(in.Limit, 20, 100))
		if err != nil {
			return toolErr(err), listOut[biz.Customer]{}, nil
		}
		return nil, listOut[biz.Customer]{Items: items, Total: len(items)}, nil
	})

	type idIn struct {
		ID int64 `json:"id" jsonschema:"entity id"`
	}
	addTool(ts, &mcp.Tool{
		Name:        "get_customer",
		Description: "Get one customer with order count, total revenue and last order date.",
		Annotations: readOnly(),
	}, func(ctx context.Context, _ *mcp.CallToolRequest, in idIn) (*mcp.CallToolResult, biz.CustomerWithStats, error) {
		c, err := st.GetCustomer(ctx, in.ID)
		if err != nil {
			return toolErr(err), biz.CustomerWithStats{}, nil
		}
		return nil, *c, nil
	})

	type customerOrdersIn struct {
		CustomerID int64  `json:"customer_id" jsonschema:"customer id"`
		Status     string `json:"status,omitempty" jsonschema:"filter by order status: pending, paid, shipped, delivered, cancelled, refunded"`
		Limit      int    `json:"limit,omitempty" jsonschema:"page size (default 20, max 200)"`
		Offset     int    `json:"offset,omitempty" jsonschema:"page offset"`
	}
	addTool(ts, &mcp.Tool{
		Name:        "customer_orders",
		Description: "List the orders of one customer, newest first.",
		Annotations: readOnly(),
	}, func(ctx context.Context, _ *mcp.CallToolRequest, in customerOrdersIn) (*mcp.CallToolResult, listOut[biz.Order], error) {
		limit, offset := clampLimit(in.Limit, 20, 200), clampOffset(in.Offset)
		items, total, err := st.ListOrders(ctx, biz.ListOrdersParams{
			CustomerID: in.CustomerID, Status: in.Status, Limit: limit, Offset: offset,
		})
		if err != nil {
			return toolErr(err), listOut[biz.Order]{}, nil
		}
		return nil, listOut[biz.Order]{Items: items, Total: total, Limit: limit, Offset: offset}, nil
	})

	type updateCustomerContactIn struct {
		CustomerID int64  `json:"customer_id" jsonschema:"customer id"`
		Email      string `json:"email,omitempty" jsonschema:"new email address (left unchanged when empty)"`
		Phone      string `json:"phone,omitempty" jsonschema:"new phone number (left unchanged when empty)"`
	}
	addTool(ts, &mcp.Tool{
		Name:        "update_customer_contact",
		Description: "Update the contact details of a customer. WRITE: requires human approval.",
		Annotations: writeOnly(),
	}, func(ctx context.Context, _ *mcp.CallToolRequest, in updateCustomerContactIn) (*mcp.CallToolResult, biz.Customer, error) {
		c, err := st.UpdateCustomerContact(ctx, in.CustomerID, in.Email, in.Phone)
		if err != nil {
			return toolErr(err), biz.Customer{}, nil
		}
		return nil, *c, nil
	})

	// ------------------------------------------------------------------
	// Orders
	// ------------------------------------------------------------------
	type timeRangeIn struct {
		Status       string     `json:"status,omitempty" jsonschema:"filter by order status: pending, paid, shipped, delivered, cancelled, refunded"`
		PlacedAfter  *time.Time `json:"placed_after,omitempty" jsonschema:"only orders placed at or after this instant (RFC 3339)"`
		PlacedBefore *time.Time `json:"placed_before,omitempty" jsonschema:"only orders placed strictly before this instant (RFC 3339)"`
	}
	addTool(ts, &mcp.Tool{
		Name:        "list_orders",
		Description: "List orders newest first with paging. Returns sizeable payloads: filter and aggregate in code instead of pulling everything.",
		Annotations: readOnly(),
	}, func(ctx context.Context, _ *mcp.CallToolRequest, in struct {
		Status       string     `json:"status,omitempty" jsonschema:"filter by order status: pending, paid, shipped, delivered, cancelled, refunded"`
		PlacedAfter  *time.Time `json:"placed_after,omitempty" jsonschema:"only orders placed at or after this instant (RFC 3339)"`
		PlacedBefore *time.Time `json:"placed_before,omitempty" jsonschema:"only orders placed strictly before this instant (RFC 3339)"`
		Limit        int        `json:"limit,omitempty" jsonschema:"page size (default 20, max 200)"`
		Offset       int        `json:"offset,omitempty" jsonschema:"page offset (default 0)"`
	}) (*mcp.CallToolResult, listOut[biz.Order], error) {
		limit, offset := clampLimit(in.Limit, 20, 200), clampOffset(in.Offset)
		items, total, err := st.ListOrders(ctx, biz.ListOrdersParams{
			Status: in.Status, PlacedAfter: in.PlacedAfter, PlacedBefore: in.PlacedBefore,
			Limit: limit, Offset: offset,
		})
		if err != nil {
			return toolErr(err), listOut[biz.Order]{}, nil
		}
		return nil, listOut[biz.Order]{Items: items, Total: total, Limit: limit, Offset: offset}, nil
	})

	addTool(ts, &mcp.Tool{
		Name:        "search_orders",
		Description: "Search orders by note, customer name or customer id.",
		Annotations: readOnly(),
	}, func(ctx context.Context, _ *mcp.CallToolRequest, in struct {
		Query  string `json:"query" jsonschema:"search text matched against note or customer name, or a customer id as digits"`
		Status string `json:"status,omitempty" jsonschema:"filter by order status: pending, paid, shipped, delivered, cancelled, refunded"`
		Limit  int    `json:"limit,omitempty" jsonschema:"maximum results (default 20, max 100)"`
	}) (*mcp.CallToolResult, listOut[biz.Order], error) {
		if in.Query == "" {
			return toolErr(errEmptyQuery()), listOut[biz.Order]{}, nil
		}
		items, err := st.SearchOrders(ctx, in.Query, in.Status, clampLimit(in.Limit, 20, 100))
		if err != nil {
			return toolErr(err), listOut[biz.Order]{}, nil
		}
		return nil, listOut[biz.Order]{Items: items, Total: len(items)}, nil
	})

	addTool(ts, &mcp.Tool{
		Name:        "get_order",
		Description: "Get one order with its line items and the customer record.",
		Annotations: readOnly(),
	}, func(ctx context.Context, _ *mcp.CallToolRequest, in idIn) (*mcp.CallToolResult, biz.OrderDetail, error) {
		d, err := st.GetOrder(ctx, in.ID)
		if err != nil {
			return toolErr(err), biz.OrderDetail{}, nil
		}
		return nil, *d, nil
	})

	addTool(ts, &mcp.Tool{
		Name:        "order_events",
		Description: "Get the full event timeline of an order (created, payment, fulfillment, shipment, notes...). Can be large: prefer orders_stats or revenue tools for aggregate questions.",
		Annotations: readOnly(),
	}, func(ctx context.Context, _ *mcp.CallToolRequest, in struct {
		OrderID int64 `json:"order_id" jsonschema:"order id"`
		Limit   int   `json:"limit,omitempty" jsonschema:"maximum events (default 100, max 500)"`
	}) (*mcp.CallToolResult, listOut[biz.OrderEvent], error) {
		items, total, err := st.ListOrderEvents(ctx, in.OrderID, clampLimit(in.Limit, 100, 500))
		if err != nil {
			return toolErr(err), listOut[biz.OrderEvent]{}, nil
		}
		return nil, listOut[biz.OrderEvent]{Items: items, Total: total}, nil
	})

	addTool(ts, &mcp.Tool{
		Name:        "orders_stats",
		Description: "Aggregate orders matching filters: count, revenue, average value, per-status breakdown. Compact: use this for volume questions instead of list_orders.",
		Annotations: readOnly(),
	}, func(ctx context.Context, _ *mcp.CallToolRequest, in timeRangeIn) (*mcp.CallToolResult, biz.OrdersStats, error) {
		s, err := st.Stats(ctx, biz.OrdersStatsParams{
			Status: in.Status, PlacedAfter: in.PlacedAfter, PlacedBefore: in.PlacedBefore,
		})
		if err != nil {
			return toolErr(err), biz.OrdersStats{}, nil
		}
		return nil, *s, nil
	})

	addTool(ts, &mcp.Tool{
		Name:        "revenue_by_month",
		Description: "Monthly revenue and order counts for the last N months. Compact aggregation.",
		Annotations: readOnly(),
	}, func(ctx context.Context, _ *mcp.CallToolRequest, in struct {
		Months int `json:"months,omitempty" jsonschema:"number of months to aggregate (default 12, max 36)"`
	}) (*mcp.CallToolResult, listOut[biz.MonthRevenue], error) {
		items, err := st.RevenueByMonth(ctx, clampLimit(in.Months, 12, 36))
		if err != nil {
			return toolErr(err), listOut[biz.MonthRevenue]{}, nil
		}
		return nil, listOut[biz.MonthRevenue]{Items: items, Total: len(items)}, nil
	})

	addTool(ts, &mcp.Tool{
		Name:        "daily_revenue",
		Description: "Daily revenue and order counts for the last N days. Compact aggregation.",
		Annotations: readOnly(),
	}, func(ctx context.Context, _ *mcp.CallToolRequest, in struct {
		Days int `json:"days,omitempty" jsonschema:"number of days to aggregate (default 30, max 120)"`
	}) (*mcp.CallToolResult, listOut[biz.DayRevenue], error) {
		items, err := st.DailyRevenue(ctx, clampLimit(in.Days, 30, 120))
		if err != nil {
			return toolErr(err), listOut[biz.DayRevenue]{}, nil
		}
		return nil, listOut[biz.DayRevenue]{Items: items, Total: len(items)}, nil
	})

	addTool(ts, &mcp.Tool{
		Name:        "top_customers",
		Description: "Customers ranked by revenue (excluding cancelled orders).",
		Annotations: readOnly(),
	}, func(ctx context.Context, _ *mcp.CallToolRequest, in struct {
		Limit       int        `json:"limit,omitempty" jsonschema:"maximum customers (default 10, max 100)"`
		PlacedAfter *time.Time `json:"placed_after,omitempty" jsonschema:"only orders placed at or after this instant (RFC 3339)"`
	}) (*mcp.CallToolResult, listOut[biz.TopCustomer], error) {
		items, err := st.TopCustomers(ctx, clampLimit(in.Limit, 10, 100), in.PlacedAfter)
		if err != nil {
			return toolErr(err), listOut[biz.TopCustomer]{}, nil
		}
		return nil, listOut[biz.TopCustomer]{Items: items, Total: len(items)}, nil
	})

	type applyOrderDiscountIn struct {
		OrderID int64  `json:"order_id" jsonschema:"order id"`
		Percent int    `json:"percent" jsonschema:"discount percentage between 1 and 100"`
		Note    string `json:"note,omitempty" jsonschema:"reason recorded in the order timeline"`
	}
	addTool(ts, &mcp.Tool{
		Name:        "apply_order_discount",
		Description: "Reduce an order total by a percentage and record the change in the timeline. WRITE: requires human approval.",
		Annotations: writeOnly(),
	}, func(ctx context.Context, _ *mcp.CallToolRequest, in applyOrderDiscountIn) (*mcp.CallToolResult, biz.Order, error) {
		o, err := st.ApplyOrderDiscount(ctx, in.OrderID, in.Percent, in.Note)
		if err != nil {
			return toolErr(err), biz.Order{}, nil
		}
		return nil, *o, nil
	})

	type cancelOrderIn struct {
		OrderID int64  `json:"order_id" jsonschema:"order id"`
		Reason  string `json:"reason" jsonschema:"mandatory cancellation reason"`
	}
	addTool(ts, &mcp.Tool{
		Name:        "cancel_order",
		Description: "Cancel a pending or paid order, void its open invoice and record the reason. WRITE: requires human approval.",
		Annotations: writeOnly(),
	}, func(ctx context.Context, _ *mcp.CallToolRequest, in cancelOrderIn) (*mcp.CallToolResult, biz.Order, error) {
		o, err := st.CancelOrder(ctx, in.OrderID, in.Reason)
		if err != nil {
			return toolErr(err), biz.Order{}, nil
		}
		return nil, *o, nil
	})

	// ------------------------------------------------------------------
	// Tickets
	// ------------------------------------------------------------------
	addTool(ts, &mcp.Tool{
		Name:        "list_tickets",
		Description: "List support tickets newest-first with paging. Sizeable payloads: prefer search_tickets or aggregate with code.",
		Annotations: readOnly(),
	}, func(ctx context.Context, _ *mcp.CallToolRequest, in struct {
		Status   string `json:"status,omitempty" jsonschema:"filter by ticket status: open, pending, resolved, closed"`
		Priority string `json:"priority,omitempty" jsonschema:"filter by priority: low, normal, high, urgent"`
		Limit    int    `json:"limit,omitempty" jsonschema:"page size (default 20, max 200)"`
		Offset   int    `json:"offset,omitempty" jsonschema:"page offset"`
	}) (*mcp.CallToolResult, listOut[biz.Ticket], error) {
		limit, offset := clampLimit(in.Limit, 20, 200), clampOffset(in.Offset)
		items, total, err := st.ListTickets(ctx, biz.ListTicketsParams{
			Status: in.Status, Priority: in.Priority, Limit: limit, Offset: offset,
		})
		if err != nil {
			return toolErr(err), listOut[biz.Ticket]{}, nil
		}
		return nil, listOut[biz.Ticket]{Items: items, Total: total, Limit: limit, Offset: offset}, nil
	})

	addTool(ts, &mcp.Tool{
		Name:        "search_tickets",
		Description: "Search tickets by subject or body (case-insensitive substring).",
		Annotations: readOnly(),
	}, func(ctx context.Context, _ *mcp.CallToolRequest, in struct {
		Query  string `json:"query" jsonschema:"search text matched against subject or body"`
		Status string `json:"status,omitempty" jsonschema:"filter by ticket status: open, pending, resolved, closed"`
		Limit  int    `json:"limit,omitempty" jsonschema:"maximum results (default 20, max 100)"`
	}) (*mcp.CallToolResult, listOut[biz.Ticket], error) {
		if in.Query == "" {
			return toolErr(errEmptyQuery()), listOut[biz.Ticket]{}, nil
		}
		items, err := st.SearchTickets(ctx, in.Query, in.Status, clampLimit(in.Limit, 20, 100))
		if err != nil {
			return toolErr(err), listOut[biz.Ticket]{}, nil
		}
		return nil, listOut[biz.Ticket]{Items: items, Total: len(items)}, nil
	})

	addTool(ts, &mcp.Tool{
		Name:        "get_ticket",
		Description: "Get one ticket with its full message thread. Can be large.",
		Annotations: readOnly(),
	}, func(ctx context.Context, _ *mcp.CallToolRequest, in idIn) (*mcp.CallToolResult, biz.TicketDetail, error) {
		d, err := st.GetTicket(ctx, in.ID)
		if err != nil {
			return toolErr(err), biz.TicketDetail{}, nil
		}
		return nil, *d, nil
	})

	addTool(ts, &mcp.Tool{
		Name:        "ticket_messages",
		Description: "Get the message thread of a ticket, oldest first. Can be large: bound it with the limit parameter.",
		Annotations: readOnly(),
	}, func(ctx context.Context, _ *mcp.CallToolRequest, in struct {
		TicketID int64 `json:"ticket_id" jsonschema:"ticket id"`
		Limit    int   `json:"limit,omitempty" jsonschema:"maximum messages returned (default 500, max 500)"`
	}) (*mcp.CallToolResult, listOut[biz.TicketMessage], error) {
		items, err := st.TicketMessages(ctx, in.TicketID, in.Limit)
		if err != nil {
			return toolErr(err), listOut[biz.TicketMessage]{}, nil
		}
		return nil, listOut[biz.TicketMessage]{Items: items, Total: len(items)}, nil
	})

	type updateTicketStatusIn struct {
		TicketID       int64  `json:"ticket_id" jsonschema:"ticket id"`
		Status         string `json:"status" jsonschema:"new ticket status: open, pending, resolved or closed"`
		ResolutionNote string `json:"resolution_note,omitempty" jsonschema:"note appended as a system message"`
	}
	addTool(ts, &mcp.Tool{
		Name:        "update_ticket_status",
		Description: "Change a ticket status (optionally appending a resolution note). WRITE: requires human approval.",
		Annotations: writeOnly(),
	}, func(ctx context.Context, _ *mcp.CallToolRequest, in updateTicketStatusIn) (*mcp.CallToolResult, biz.TicketDetail, error) {
		d, err := st.UpdateTicketStatus(ctx, in.TicketID, in.Status, in.ResolutionNote)
		if err != nil {
			return toolErr(err), biz.TicketDetail{}, nil
		}
		return nil, *d, nil
	})

	type addTicketMessageIn struct {
		TicketID int64  `json:"ticket_id" jsonschema:"ticket id"`
		Author   string `json:"author,omitempty" jsonschema:"message author: customer, agent or system (default agent)"`
		Body     string `json:"body" jsonschema:"message body"`
	}
	addTool(ts, &mcp.Tool{
		Name:        "add_ticket_message",
		Description: "Append a message to a ticket conversation. WRITE: requires human approval.",
		Annotations: writeOnly(),
	}, func(ctx context.Context, _ *mcp.CallToolRequest, in addTicketMessageIn) (*mcp.CallToolResult, biz.TicketMessage, error) {
		author := in.Author
		if author == "" {
			author = "agent"
		}
		m, err := st.AddTicketMessage(ctx, in.TicketID, author, in.Body)
		if err != nil {
			return toolErr(err), biz.TicketMessage{}, nil
		}
		return nil, *m, nil
	})

	// ------------------------------------------------------------------
	// Products
	// ------------------------------------------------------------------
	addTool(ts, &mcp.Tool{
		Name:        "list_products",
		Description: "List catalog products with paging.",
		Annotations: readOnly(),
	}, func(ctx context.Context, _ *mcp.CallToolRequest, in struct {
		Category string `json:"category,omitempty" jsonschema:"filter by category"`
		Active   *bool  `json:"active,omitempty" jsonschema:"filter by sellable flag"`
		Limit    int    `json:"limit,omitempty" jsonschema:"page size (default 20, max 200)"`
		Offset   int    `json:"offset,omitempty" jsonschema:"page offset"`
	}) (*mcp.CallToolResult, listOut[biz.Product], error) {
		limit, offset := clampLimit(in.Limit, 20, 200), clampOffset(in.Offset)
		items, total, err := st.ListProducts(ctx, biz.ListProductsParams{
			Category: in.Category, Active: in.Active, Limit: limit, Offset: offset,
		})
		if err != nil {
			return toolErr(err), listOut[biz.Product]{}, nil
		}
		return nil, listOut[biz.Product]{Items: items, Total: total, Limit: limit, Offset: offset}, nil
	})

	addTool(ts, &mcp.Tool{
		Name:        "search_products",
		Description: "Search products by name, sku or category.",
		Annotations: readOnly(),
	}, func(ctx context.Context, _ *mcp.CallToolRequest, in searchIn) (*mcp.CallToolResult, listOut[biz.Product], error) {
		if in.Query == "" {
			return toolErr(errEmptyQuery()), listOut[biz.Product]{}, nil
		}
		items, err := st.SearchProducts(ctx, in.Query, clampLimit(in.Limit, 20, 100))
		if err != nil {
			return toolErr(err), listOut[biz.Product]{}, nil
		}
		return nil, listOut[biz.Product]{Items: items, Total: len(items)}, nil
	})

	addTool(ts, &mcp.Tool{
		Name:        "get_product",
		Description: "Get one product with its stock level.",
		Annotations: readOnly(),
	}, func(ctx context.Context, _ *mcp.CallToolRequest, in idIn) (*mcp.CallToolResult, biz.Product, error) {
		p, err := st.GetProduct(ctx, in.ID)
		if err != nil {
			return toolErr(err), biz.Product{}, nil
		}
		return nil, *p, nil
	})

	addTool(ts, &mcp.Tool{
		Name:        "low_stock_products",
		Description: "List active products at or below a stock threshold.",
		Annotations: readOnly(),
	}, func(ctx context.Context, _ *mcp.CallToolRequest, in struct {
		Threshold int `json:"threshold,omitempty" jsonschema:"stock threshold (default 20)"`
		Limit     int `json:"limit,omitempty" jsonschema:"maximum results (default 20, max 200)"`
	}) (*mcp.CallToolResult, listOut[biz.Product], error) {
		threshold := in.Threshold
		if threshold <= 0 {
			threshold = 20
		}
		items, err := st.LowStockProducts(ctx, threshold, clampLimit(in.Limit, 20, 200))
		if err != nil {
			return toolErr(err), listOut[biz.Product]{}, nil
		}
		return nil, listOut[biz.Product]{Items: items, Total: len(items)}, nil
	})

	// ------------------------------------------------------------------
	// Email (simulated)
	// ------------------------------------------------------------------
	type sendEmailIn struct {
		To      string `json:"to" jsonschema:"recipient email address"`
		Subject string `json:"subject" jsonschema:"email subject"`
		Body    string `json:"body" jsonschema:"email body"`
	}
	addTool(ts, &mcp.Tool{
		Name:        "send_email",
		Description: "Send an email to a customer (simulated: recorded in the demo database, no real delivery). WRITE: requires human approval.",
		Annotations: writeOnly(),
	}, func(ctx context.Context, _ *mcp.CallToolRequest, in sendEmailIn) (*mcp.CallToolResult, biz.EmailSent, error) {
		e, err := st.SendEmail(ctx, in.To, in.Subject, in.Body)
		if err != nil {
			return toolErr(err), biz.EmailSent{}, nil
		}
		return nil, *e, nil
	})
	return ts.err
}
