package biz

import (
	"context"
	"fmt"
	"strings"
)

// ListProductsParams filters the product list.
type ListProductsParams struct {
	Category string
	Active   *bool
	Limit    int
	Offset   int
}

// ListProducts returns a page of products and the total count.
func (s *Store) ListProducts(ctx context.Context, p ListProductsParams) ([]Product, int, error) {
	w := &whereBuilder{}
	if p.Category != "" {
		w.add("category = $%d", strings.ToLower(p.Category))
	}
	if p.Active != nil {
		w.add("is_active = $%d", *p.Active)
	}

	var total int
	if err := s.DB.GetContext(ctx, &total,
		"SELECT count(*) FROM biz.products"+w.sql(), w.args...); err != nil {
		return nil, 0, fmt.Errorf("count products: %w", err)
	}

	var out []Product
	q := "SELECT id, sku, name, category, unit_price, stock, is_active FROM biz.products" +
		w.sql() + fmt.Sprintf(" ORDER BY id LIMIT $%d OFFSET $%d", len(w.args)+1, len(w.args)+2)
	if err := s.DB.SelectContext(ctx, &out, q, append(w.args, p.Limit, p.Offset)...); err != nil {
		return nil, 0, fmt.Errorf("list products: %w", err)
	}
	return out, total, nil
}

// SearchProducts matches name, sku or category with ILIKE.
func (s *Store) SearchProducts(ctx context.Context, query string, limit int) ([]Product, error) {
	var out []Product
	err := s.DB.SelectContext(ctx, &out, `
		SELECT id, sku, name, category, unit_price, stock, is_active
		FROM biz.products
		WHERE name ILIKE $1 OR sku ILIKE $1 OR category ILIKE $1
		ORDER BY id LIMIT $2`, "%"+query+"%", limit)
	if err != nil {
		return nil, fmt.Errorf("search products: %w", err)
	}
	return out, nil
}

// GetProduct returns a single product.
func (s *Store) GetProduct(ctx context.Context, id int64) (*Product, error) {
	var p Product
	err := s.DB.GetContext(ctx, &p,
		`SELECT id, sku, name, category, unit_price, stock, is_active
		 FROM biz.products WHERE id = $1`, id)
	if err != nil {
		return nil, wrapNotFound("get product", err)
	}
	return &p, nil
}

// LowStockProducts returns active products at or below the threshold.
func (s *Store) LowStockProducts(ctx context.Context, threshold, limit int) ([]Product, error) {
	var out []Product
	err := s.DB.SelectContext(ctx, &out, `
		SELECT id, sku, name, category, unit_price, stock, is_active
		FROM biz.products
		WHERE is_active AND stock <= $1
		ORDER BY stock ASC, id
		LIMIT $2`, threshold, limit)
	if err != nil {
		return nil, fmt.Errorf("low stock products: %w", err)
	}
	return out, nil
}
