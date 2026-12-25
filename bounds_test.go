package odf

import (
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/go-richdoc/richdoc"
)

const (
	repeatedRow = `<table:table-row table:number-rows-repeated="65536"><table:table-cell><text:p>x</text:p></table:table-cell></table:table-row>`
	plainRow    = `<table:table-row><table:table-cell><text:p>x</text:p></table:table-cell></table:table-row>`
)

func odsOf(t *testing.T, body string) []byte {
	t.Helper()
	return zipOf(t, [2]string{"mimetype", odsMime}, [2]string{"content.xml", sheetOf(body)})
}

func odtOf(t *testing.T, body string) []byte {
	t.Helper()
	return zipOf(t,
		[2]string{"mimetype", "application/vnd.oasis.opendocument.text"},
		[2]string{"content.xml", `<?xml version="1.0" encoding="UTF-8"?>
<office:document-content
 xmlns:office="urn:oasis:names:tc:opendocument:xmlns:office:1.0"
 xmlns:text="urn:oasis:names:tc:opendocument:xmlns:text:1.0"
 office:version="1.3"><office:body><office:text>` + body +
			`</office:text></office:body></office:document-content>`})
}

func table(rows ...string) string {
	return `<table:table table:name="S">` + strings.Join(rows, "") + `</table:table>`
}

func refused(t *testing.T, err error, what string, limit int) {
	t.Helper()
	var le *LimitError
	if !errors.As(err, &le) || !errors.Is(err, ErrTooLarge) {
		t.Fatalf("got %v, want a LimitError", err)
	}
	if !strings.Contains(le.What, what) || le.Limit != limit {
		t.Fatalf("got %q limit %d, want %q limit %d", le.What, le.Limit, what, limit)
	}
}

// A row without cells spends nothing, however often it is repeated.
func TestARowWithoutCellsCostsNothing(t *testing.T) {
	p := &parser{cellsLeft: 1}
	defer func() {
		if r := recover(); r != nil {
			t.Fatalf("a width of zero: %v", r)
		}
	}()
	if err := p.takeCells(65536, 0); err != nil || p.cellsLeft != 1 {
		t.Fatalf("error %v, %d cells left, want none and 1", err, p.cellsLeft)
	}
}

// Each element is under the cap on one repeat; it is their sum that was not
// bounded. 4 000 of these ran out of 4 GiB.
func TestRepeatedRowsAreRefused(t *testing.T) {
	src := odsOf(t, table(strings.Repeat(repeatedRow, 4000)))
	if len(src) > 4096 {
		t.Fatalf("the bomb is %d bytes on disk", len(src))
	}
	_, err := Parse(src)
	refused(t, err, "table cells", DefaultMaxCells)
}

func TestTheCellBudgetIsSharedByTables(t *testing.T) {
	two := table(plainRow, plainRow) + table(plainRow, plainRow)
	src := odsOf(t, two)
	if _, err := ParseContext(context.Background(), src, Options{MaxCells: 4}); err != nil {
		t.Fatalf("four cells under a limit of four: %v", err)
	}
	_, err := ParseContext(context.Background(), src, Options{MaxCells: 3})
	refused(t, err, "table cells", 3)
	if got := err.Error(); got != "odf: more than 3 table cells in the spreadsheet" {
		t.Fatalf("message %q", got)
	}
}

func TestHeaderRowsPayToo(t *testing.T) {
	src := odsOf(t, table(`<table:table-header-rows>`, plainRow, plainRow, `<table:table-row/></table:table-header-rows>`))
	if _, err := ParseContext(context.Background(), src, Options{MaxCells: 2}); err != nil {
		t.Fatalf("two cells under a limit of two: %v", err)
	}
	_, err := ParseContext(context.Background(), src, Options{MaxCells: 1})
	refused(t, err, "table cells", 1)
}

// A row is bounded while it is read, before anything is trimmed from it: its
// padding counts against the width, though not against the budget.
func TestOneWideRowIsRefused(t *testing.T) {
	wide := `<table:table-cell table:number-columns-repeated="1024"/>`
	src := odsOf(t, table(`<table:table-row>`+wide+wide+`</table:table-row>`))
	if _, err := ParseContext(context.Background(), src, Options{MaxCells: 2048}); err != nil {
		t.Fatalf("padding only, within the width: %v", err)
	}
	_, err := ParseContext(context.Background(), src, Options{MaxCells: 2047})
	refused(t, err, "table cells", 2047)

	// One real cell padded to 1 025.
	one := `<table:table-cell><text:p>x</text:p></table:table-cell>`
	src = odsOf(t, table(`<table:table-row>`+one+wide+`</table:table-row>`))
	_, err = ParseContext(context.Background(), src, Options{MaxCells: 1000})
	refused(t, err, "table cells", 1000)
}

// A row without cells is still read, so it is still a place to stop.
func TestEveryRowIsALookAtTheContext(t *testing.T) {
	const rows = 100000
	src := odsOf(t, table(strings.Repeat("<table:table-row/>", rows)))
	c := &doneAfter{Context: context.Background(), left: 1 << 30}
	if _, err := ParseContext(c, src, Options{}); err != nil {
		t.Fatal(err)
	}
	// Entry, two package entries and the table block, then the rows.
	if c.looks != 4+rows {
		t.Fatalf("looked %d times, want %d", c.looks, 4+rows)
	}
}

// The nesting and page ceilings are refusals for size too.
func TestDepthAndPageCeilingsAreErrTooLarge(t *testing.T) {
	for _, err := range []error{errTooDeep{}, errTooManyPages{}} {
		if !errors.Is(err, ErrTooLarge) {
			t.Errorf("%T does not match ErrTooLarge", err)
		}
		if errors.Is(err, context.Canceled) {
			t.Errorf("%T matches anything", err)
		}
	}
}

// The padding every sheet row ends with must not stay allocated behind the
// cells that are kept.
func TestTrimmedPaddingIsNotKept(t *testing.T) {
	row := `<table:table-row><table:table-cell><text:p>x</text:p></table:table-cell><table:table-cell table:number-columns-repeated="1024"/></table:table-row>`
	doc, err := Parse(odsOf(t, table(row, row)))
	if err != nil {
		t.Fatal(err)
	}
	var seen int
	for _, b := range doc.Blocks {
		tb, ok := b.(richdoc.Table)
		if !ok {
			continue
		}
		for _, r := range append([][]richdoc.Cell{tb.Header}, tb.Rows...) {
			if len(r) == 0 {
				continue
			}
			seen++
			if cap(r) > 16 {
				t.Fatalf("a row of %d cells holds room for %d", len(r), cap(r))
			}
		}
	}
	if seen == 0 {
		t.Fatal("no row was looked at")
	}
}

func TestTextSpacesAreRefused(t *testing.T) {
	src := odtOf(t, `<text:p><text:s text:c="3"/>a<text:s text:c="2"/></text:p>`)
	if _, err := ParseContext(context.Background(), src, Options{MaxSpaces: 5}); err != nil {
		t.Fatalf("five spaces under a limit of five: %v", err)
	}
	_, err := ParseContext(context.Background(), src, Options{MaxSpaces: 4})
	refused(t, err, "spaces", 4)

	// The largest count panicked in strings.Repeat. It comes second, so that
	// a missing check is first reported by the assertion above.
	_, err = Parse(odtOf(t, `<text:p><text:s text:c="9223372036854775807"/></text:p>`))
	refused(t, err, "spaces", DefaultMaxSpaces)
}

func TestAPackageCeilingIsErrTooLarge(t *testing.T) {
	if !errors.Is(errTooLarge{}, ErrTooLarge) {
		t.Fatal("the package ceilings do not match ErrTooLarge")
	}
	if errors.Is(errTooLarge{}, context.Canceled) {
		t.Fatal("they match anything")
	}
}

// doneAfter is a context that is done from its n+1th look, so that each place
// that looks can be told from the others by where the parse stopped.
type doneAfter struct {
	context.Context
	left, looks int
}

func (c *doneAfter) Err() error {
	c.looks++
	if c.left == 0 {
		return context.Canceled
	}
	c.left--
	return nil
}

func TestParseContextStops(t *testing.T) {
	src := odsOf(t, table(plainRow, plainRow))
	all := &doneAfter{Context: context.Background(), left: 1 << 20}
	if _, err := ParseContext(all, src, Options{}); err != nil {
		t.Fatal(err)
	}
	// Entry, two package entries, the table block, and each row and its cell.
	if all.looks != 8 {
		t.Fatalf("looked %d times, want 8", all.looks)
	}
	for n := 0; n < all.looks; n++ {
		c := &doneAfter{Context: context.Background(), left: n}
		doc, err := ParseContext(c, src, Options{})
		if doc != nil || !errors.Is(err, context.Canceled) {
			t.Fatalf("done at look %d: %v, %v", n+1, doc, err)
		}
		if c.looks != n+1 {
			t.Fatalf("done at look %d, it went on to %d", n+1, c.looks)
		}
	}
}

func FuzzSheetCells(f *testing.F) {
	f.Add(table(repeatedRow, repeatedRow), 100, 100)
	f.Add(table(plainRow), 1, 1)
	f.Add(table(`<table:table-row table:number-rows-repeated="-1"><table:table-cell table:number-columns-repeated="99999999999"><text:p><text:s text:c="9223372036854775807"/></text:p></table:table-cell></table:table-row>`), 2048, 8)
	f.Fuzz(func(t *testing.T, body string, maxCells, maxSpaces int) {
		opt := Options{MaxCells: 1 + abs(maxCells)%4096, MaxSpaces: 1 + abs(maxSpaces)%4096}
		doc, err := ParseContext(context.Background(), odsOf(t, body), opt)
		if err != nil {
			return
		}
		cells := 0
		for _, b := range doc.Blocks {
			if tb, ok := b.(richdoc.Table); ok {
				cells += len(tb.Header)
				for _, r := range tb.Rows {
					cells += len(r)
				}
			}
		}
		if cells > opt.MaxCells {
			t.Fatalf("%d cells under a limit of %d", cells, opt.MaxCells)
		}
	})
}

func abs(n int) int {
	if n < 0 {
		return -(n + 1)
	}
	return n
}
