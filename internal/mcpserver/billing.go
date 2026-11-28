package mcpserver

import (
	"context"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/codemode/codemode/internal/biz"
)

// registerBilling installs the 9 billing tools.
func registerBilling(server *mcp.Server, st *biz.Store) error {
	ts := &toolSet{srv: server, st: st}
	type listOut[T any] struct {
		Items  []T `json:"items" jsonschema:"page items"`
		Total  int `json:"total" jsonschema:"total matching rows"`
		Limit  int `json:"limit" jsonschema:"page size used"`
		Offset int `json:"offset" jsonschema:"page offset used"`
	}
	type idIn struct {
		ID int64 `json:"id" jsonschema:"entity id"`
	}

	addTool(ts, &mcp.Tool{
		Name:        "get_invoice",
		Description: "Get one invoice with its payment attempts.",
		Annotations: readOnly(),
	}, func(ctx context.Context, _ *mcp.CallToolRequest, in idIn) (*mcp.CallToolResult, biz.InvoiceDetail, error) {
		d, err := st.GetInvoice(ctx, in.ID)
		if err != nil {
			return toolErr(err), biz.InvoiceDetail{}, nil
		}
		return nil, *d, nil
	})

	addTool(ts, &mcp.Tool{
		Name:        "list_invoices",
		Description: "List invoices newest-first with paging. Sizeable payloads: aggregate in code or use unpaid_totals.",
		Annotations: readOnly(),
	}, func(ctx context.Context, _ *mcp.CallToolRequest, in struct {
		Status      string     `json:"status,omitempty" jsonschema:"filter by invoice status: draft, issued, paid, overdue, void"`
		IssuedAfter *time.Time `json:"issued_after,omitempty" jsonschema:"only invoices issued at or after this instant (RFC 3339)"`
		Limit       int        `json:"limit,omitempty" jsonschema:"page size (default 20, max 200)"`
		Offset      int        `json:"offset,omitempty" jsonschema:"page offset"`
	}) (*mcp.CallToolResult, listOut[biz.Invoice], error) {
		limit, offset := clampLimit(in.Limit, 20, 200), clampOffset(in.Offset)
		items, total, err := st.ListInvoices(ctx, biz.ListInvoicesParams{
			Status: in.Status, IssuedAfter: in.IssuedAfter, Limit: limit, Offset: offset,
		})
		if err != nil {
			return toolErr(err), listOut[biz.Invoice]{}, nil
		}
		return nil, listOut[biz.Invoice]{Items: items, Total: total, Limit: limit, Offset: offset}, nil
	})

	addTool(ts, &mcp.Tool{
		Name:        "search_invoices",
		Description: "Search invoices by invoice number or related order id.",
		Annotations: readOnly(),
	}, func(ctx context.Context, _ *mcp.CallToolRequest, in struct {
		Query string `json:"query" jsonschema:"invoice number substring or order id as digits"`
		Limit int    `json:"limit,omitempty" jsonschema:"maximum results (default 20, max 100)"`
	}) (*mcp.CallToolResult, listOut[biz.Invoice], error) {
		if in.Query == "" {
			return toolErr(errEmptyQuery()), listOut[biz.Invoice]{}, nil
		}
		items, err := st.SearchInvoices(ctx, in.Query, clampLimit(in.Limit, 20, 100))
		if err != nil {
			return toolErr(err), listOut[biz.Invoice]{}, nil
		}
		return nil, listOut[biz.Invoice]{Items: items, Total: len(items)}, nil
	})

	addTool(ts, &mcp.Tool{
		Name:        "overdue_invoices",
		Description: "List unpaid invoices past their due date by at least the given number of days.",
		Annotations: readOnly(),
	}, func(ctx context.Context, _ *mcp.CallToolRequest, in struct {
		DaysLate int `json:"days_late,omitempty" jsonschema:"minimum days past due (default 0)"`
		Limit    int `json:"limit,omitempty" jsonschema:"maximum results (default 20, max 200)"`
	}) (*mcp.CallToolResult, listOut[biz.Invoice], error) {
		days := in.DaysLate
		if days < 0 {
			days = 0
		}
		items, total, err := st.OverdueInvoices(ctx, days, clampLimit(in.Limit, 20, 200))
		if err != nil {
			return toolErr(err), listOut[biz.Invoice]{}, nil
		}
		return nil, listOut[biz.Invoice]{Items: items, Total: total}, nil
	})

	addTool(ts, &mcp.Tool{
		Name:        "invoice_payments",
		Description: "List the payment attempts of an invoice.",
		Annotations: readOnly(),
	}, func(ctx context.Context, _ *mcp.CallToolRequest, in struct {
		InvoiceID int64 `json:"invoice_id" jsonschema:"invoice id"`
	}) (*mcp.CallToolResult, listOut[biz.Payment], error) {
		items, err := st.InvoicePayments(ctx, in.InvoiceID)
		if err != nil {
			return toolErr(err), listOut[biz.Payment]{}, nil
		}
		return nil, listOut[biz.Payment]{Items: items, Total: len(items)}, nil
	})

	addTool(ts, &mcp.Tool{
		Name:        "unpaid_totals",
		Description: "Aggregate outstanding invoices: count, amount (tax included) and age of the oldest. Compact: prefer this to listing invoices for totals.",
		Annotations: readOnly(),
	}, func(ctx context.Context, _ *mcp.CallToolRequest, _ struct{}) (*mcp.CallToolResult, biz.UnpaidTotals, error) {
		u, err := st.UnpaidTotals(ctx)
		if err != nil {
			return toolErr(err), biz.UnpaidTotals{}, nil
		}
		return nil, *u, nil
	})

	addTool(ts, &mcp.Tool{
		Name:        "revenue_by_category",
		Description: "Revenue, units sold and order counts per product category over the last N months. Compact aggregation.",
		Annotations: readOnly(),
	}, func(ctx context.Context, _ *mcp.CallToolRequest, in struct {
		Months int `json:"months,omitempty" jsonschema:"number of months to aggregate (default 12, max 36)"`
	}) (*mcp.CallToolResult, listOut[biz.CategoryRevenue], error) {
		items, err := st.RevenueByCategory(ctx, clampLimit(in.Months, 12, 36))
		if err != nil {
			return toolErr(err), listOut[biz.CategoryRevenue]{}, nil
		}
		return nil, listOut[biz.CategoryRevenue]{Items: items, Total: len(items)}, nil
	})

	addTool(ts, &mcp.Tool{
		Name:        "create_refund",
		Description: "Refund part or all of a paid order: records the refund, marks the payment refunded and the order refunded. WRITE: requires human approval.",
		Annotations: writeOnly(),
	}, func(ctx context.Context, _ *mcp.CallToolRequest, in struct {
		OrderID int64   `json:"order_id" jsonschema:"order id to refund"`
		Amount  float64 `json:"amount" jsonschema:"refund amount in EUR"`
		Reason  string  `json:"reason" jsonschema:"mandatory refund reason"`
	}) (*mcp.CallToolResult, biz.Refund, error) {
		r, err := st.CreateRefund(ctx, in.OrderID, in.Amount, in.Reason)
		if err != nil {
			return toolErr(err), biz.Refund{}, nil
		}
		return nil, *r, nil
	})

	addTool(ts, &mcp.Tool{
		Name:        "void_invoice",
		Description: "Void a draft, issued or overdue invoice. WRITE: requires human approval.",
		Annotations: writeOnly(),
	}, func(ctx context.Context, _ *mcp.CallToolRequest, in struct {
		InvoiceID int64  `json:"invoice_id" jsonschema:"invoice id to void"`
		Reason    string `json:"reason" jsonschema:"mandatory void reason"`
	}) (*mcp.CallToolResult, biz.Invoice, error) {
		i, err := st.VoidInvoice(ctx, in.InvoiceID, in.Reason)
		if err != nil {
			return toolErr(err), biz.Invoice{}, nil
		}
		return nil, *i, nil
	})
	return ts.err
}
