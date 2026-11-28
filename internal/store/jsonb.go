package store

import (
	"database/sql/driver"
	"encoding/json"
	"fmt"
)

// StringList maps a nullable jsonb array of strings to []string.
// A nil list is stored as SQL NULL ("all tools allowed" semantics);
// an empty non-nil list is stored as '[]' ("no tools allowed").
type StringList []string

// Scan implements sql.Scanner.
func (s *StringList) Scan(src any) error {
	switch v := src.(type) {
	case nil:
		*s = nil
		return nil
	case []byte:
		return json.Unmarshal(v, s)
	case string:
		return json.Unmarshal([]byte(v), s)
	default:
		return fmt.Errorf("StringList.Scan: unsupported source type %T", src)
	}
}

// Value implements driver.Valuer.
func (s StringList) Value() (driver.Value, error) {
	if s == nil {
		return nil, nil
	}
	b, err := json.Marshal([]string(s))
	if err != nil {
		return nil, fmt.Errorf("StringList.Value: %w", err)
	}
	return b, nil
}
