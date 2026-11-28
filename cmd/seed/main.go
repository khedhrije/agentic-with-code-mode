// Command seed recreates and loads the demonstration business database
// (schema "biz") inside the compose postgres.
package main

import (
	"context"
	"fmt"
	"os"
	"os/signal"
	"syscall"

	"github.com/codemode/codemode/internal/config"
	"github.com/codemode/codemode/internal/seed"
)

func main() {
	if err := run(); err != nil {
		fmt.Fprintln(os.Stderr, "fatal:", err)
		os.Exit(1)
	}
}

func run() error {
	cfg, err := config.Load()
	if err != nil {
		return fmt.Errorf("load config: %w", err)
	}
	if err := cfg.RequireDSN(); err != nil {
		return err
	}

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	res, err := seed.Run(ctx, cfg.DB.DSN)
	if err != nil {
		return err
	}

	fmt.Printf("seeded schema biz in %s\n", res.Duration)
	fmt.Printf("  customers      %d\n", res.Customers)
	fmt.Printf("  products       %d\n", res.Products)
	fmt.Printf("  orders         %d\n", res.Orders)
	fmt.Printf("  order_items    %d\n", res.OrderItems)
	fmt.Printf("  order_events   %d\n", res.OrderEvents)
	fmt.Printf("  tickets        %d\n", res.Tickets)
	fmt.Printf("  ticket_msgs    %d\n", res.TicketMsgs)
	fmt.Printf("  invoices       %d\n", res.Invoices)
	fmt.Printf("  payments       %d\n", res.Payments)
	fmt.Printf("  refunds        %d\n", res.Refunds)
	return nil
}
