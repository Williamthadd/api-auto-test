package domain

import (
	"bytes"
	"encoding/csv"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"time"
	"unicode/utf8"
)

// Dataset limits besides the configurable byte size.
const (
	MaxDatasetColumns = 256
	MaxPreviewRows    = 100
)

// DatasetFormat is the file format of a dataset.
type DatasetFormat string

// Dataset formats.
const (
	DatasetCSV  DatasetFormat = "csv"
	DatasetJSON DatasetFormat = "json"
)

// Dataset row selection strategies (attached to runs, PROMPT.md §3.5).
const (
	StrategySequential = "sequential"
	StrategyRandom     = "random"
	StrategyPerVU      = "per-vu"
	StrategyUniqueOnce = "unique-once"
)

// Dataset is dataset metadata; content is stored encrypted and never listed.
type Dataset struct {
	ID        uint64        `json:"id"`
	Name      string        `json:"name"`
	Format    DatasetFormat `json:"format"`
	RowCount  uint32        `json:"rowCount"`
	Columns   []string      `json:"columns"`
	SizeBytes uint32        `json:"sizeBytes"`
	SHA256    string        `json:"sha256"`
	CreatedBy *uint64       `json:"createdBy"`
	CreatedAt time.Time     `json:"createdAt"`
}

// DatasetPreview holds the first rows of a dataset.
type DatasetPreview struct {
	Columns   []string         `json:"columns"`
	Rows      []map[string]any `json:"rows"`
	TotalRows uint32           `json:"totalRows"`
}

// ParsedDataset summarizes a validated dataset file.
type ParsedDataset struct {
	Format  DatasetFormat
	Columns []string
	Rows    int
}

var utf8BOM = []byte{0xEF, 0xBB, 0xBF}

// DetectDatasetFormat picks a format from an explicit value, the file name, or the content.
func DetectDatasetFormat(explicit, filename string, data []byte) (DatasetFormat, error) {
	switch strings.ToLower(explicit) {
	case "csv":
		return DatasetCSV, nil
	case "json":
		return DatasetJSON, nil
	case "":
	default:
		return "", Invalid("format", "must be csv or json")
	}
	switch strings.ToLower(filepath.Ext(filename)) {
	case ".csv":
		return DatasetCSV, nil
	case ".json":
		return DatasetJSON, nil
	}
	if trimmed := bytes.TrimLeft(bytes.TrimPrefix(data, utf8BOM), " \t\r\n"); len(trimmed) > 0 && trimmed[0] == '[' {
		return DatasetJSON, nil
	}
	return DatasetCSV, nil
}

// ParseDataset validates data and returns its shape. CSV needs a header row;
// JSON must be an array of objects. Column names must be usable as
// {{$data.<column>}}.
func ParseDataset(format DatasetFormat, data []byte) (ParsedDataset, error) {
	if len(data) == 0 {
		return ParsedDataset{}, Invalid("file", "is empty")
	}
	data = bytes.TrimPrefix(data, utf8BOM)
	if !utf8.Valid(data) {
		return ParsedDataset{}, Invalid("file", "must be UTF-8 text")
	}
	var (
		p   ParsedDataset
		err error
	)
	switch format {
	case DatasetCSV:
		p, err = parseCSV(data, -1, nil)
	case DatasetJSON:
		p, err = parseJSON(data, -1, nil)
	default:
		return ParsedDataset{}, Invalid("format", "must be csv or json")
	}
	if err != nil {
		return ParsedDataset{}, err
	}
	if p.Rows == 0 {
		return ParsedDataset{}, Invalid("file", "contains no data rows")
	}
	return p, nil
}

// DatasetRows returns every row of a dataset as objects (CSV values are
// strings; JSON values keep their types) together with its description.
func DatasetRows(format DatasetFormat, data []byte) ([]map[string]any, ParsedDataset, error) {
	data = bytes.TrimPrefix(data, utf8BOM)
	var (
		rows []map[string]any
		p    ParsedDataset
		err  error
	)
	switch format {
	case DatasetCSV:
		p, err = parseCSV(data, -1, &rows)
	case DatasetJSON:
		p, err = parseJSON(data, -1, &rows)
	default:
		return nil, ParsedDataset{}, Invalid("format", "must be csv or json")
	}
	if err != nil {
		return nil, ParsedDataset{}, err
	}
	return rows, p, nil
}

// secretColumn mirrors the engine's rule (k6/engine/dataset.js secretColumns).
var secretColumn = regexp.MustCompile(`(?i)passw|secret|token|api[_-]?key|credential|auth|session`)

// SensitiveColumns returns the columns whose values are treated as secrets in output.
func SensitiveColumns(columns []string) []string {
	var out []string
	for _, c := range columns {
		if secretColumn.MatchString(c) {
			out = append(out, c)
		}
	}
	return out
}

// PreviewDataset returns up to limit rows. CSV values are strings; JSON
// values keep their types (numbers as json.Number).
func PreviewDataset(format DatasetFormat, data []byte, limit int) (DatasetPreview, error) {
	data = bytes.TrimPrefix(data, utf8BOM)
	rows := []map[string]any{}
	var (
		p   ParsedDataset
		err error
	)
	if format == DatasetJSON {
		p, err = parseJSON(data, limit, &rows)
	} else {
		p, err = parseCSV(data, limit, &rows)
	}
	if err != nil {
		return DatasetPreview{}, err
	}
	return DatasetPreview{Columns: p.Columns, Rows: rows}, nil
}

func validateColumns(cols []string) error {
	var v Validator
	if !v.Check(len(cols) > 0 && len(cols) <= MaxDatasetColumns, "columns", fmt.Sprintf("must have 1 to %d columns", MaxDatasetColumns)) {
		return v.Err()
	}
	seen := map[string]bool{}
	for _, c := range cols {
		if !IdentifierRe.MatchString(c) {
			v.Addf("columns", "%q is not a valid column name (letters, digits, _ or -, starting with a letter or _)", c)
		} else if seen[c] {
			v.Addf("columns", "duplicate column %q", c)
		}
		seen[c] = true
	}
	return v.Err()
}

func parseCSV(data []byte, limit int, out *[]map[string]any) (ParsedDataset, error) {
	r := csv.NewReader(bytes.NewReader(data))
	r.ReuseRecord = true
	header, err := r.Read()
	if err != nil {
		return ParsedDataset{}, Invalid("file", "invalid CSV header: %v", err)
	}
	cols := make([]string, len(header))
	for i, h := range header {
		cols[i] = strings.TrimSpace(h)
	}
	if err := validateColumns(cols); err != nil {
		return ParsedDataset{}, err
	}
	p := ParsedDataset{Format: DatasetCSV, Columns: cols}
	for {
		rec, err := r.Read()
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			return ParsedDataset{}, Invalid("file", "invalid CSV: %v", err)
		}
		p.Rows++
		if out != nil && (limit < 0 || len(*out) < limit) {
			row := make(map[string]any, len(cols))
			for i, c := range cols {
				row[c] = rec[i]
			}
			*out = append(*out, row)
		}
		if out != nil && limit >= 0 && len(*out) >= limit {
			break
		}
	}
	return p, nil
}

func parseJSON(data []byte, limit int, out *[]map[string]any) (ParsedDataset, error) {
	dec := json.NewDecoder(bytes.NewReader(data))
	dec.UseNumber()
	if tok, err := dec.Token(); err != nil || tok != json.Delim('[') {
		return ParsedDataset{}, Invalid("file", "JSON datasets must be an array of objects")
	}
	p := ParsedDataset{Format: DatasetJSON}
	seen := map[string]bool{}
	for dec.More() {
		var obj map[string]any
		if err := dec.Decode(&obj); err != nil || obj == nil {
			return ParsedDataset{}, Invalid("file", "row %d is not a JSON object", p.Rows+1)
		}
		p.Rows++
		// Column order: first appearance; new keys within an object sorted for stability.
		var fresh []string
		for k := range obj {
			if !seen[k] {
				seen[k] = true
				fresh = append(fresh, k)
			}
		}
		slices.Sort(fresh)
		p.Columns = append(p.Columns, fresh...)
		if len(p.Columns) > MaxDatasetColumns {
			return ParsedDataset{}, Invalid("columns", "must have at most %d columns", MaxDatasetColumns)
		}
		if out != nil {
			*out = append(*out, obj)
			if limit >= 0 && len(*out) >= limit {
				break
			}
		}
	}
	if out == nil || limit < 0 {
		if _, err := dec.Token(); err != nil {
			return ParsedDataset{}, Invalid("file", "invalid JSON: %v", err)
		}
		if dec.More() {
			return ParsedDataset{}, Invalid("file", "unexpected data after the JSON array")
		}
	}
	if p.Rows > 0 {
		if err := validateColumns(p.Columns); err != nil {
			return ParsedDataset{}, err
		}
	}
	return p, nil
}
