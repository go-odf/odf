package odf

import (
	"context"
	"errors"
	"fmt"

	"github.com/go-richdoc/richdoc"
)

// What a content.xml may ask to have built, over the whole document, when
// [Options] says nothing. The package ceilings in limits.go bound what is read;
// these bound what is made out of it, because a few attributes are COUNTS.
const (
	// DefaultMaxCells bounds the cells of all spreadsheet tables together.
	// The repeat attributes were capped one element at a time, and nothing
	// added the elements up: a 572 byte .ods of 200 rows, each asking to be
	// repeated 65 536 times, allocated 1.8 GB.
	DefaultMaxCells = 1 << 22

	// DefaultMaxSpaces bounds the spaces all <text:s> elements ask for. The
	// count was used as given, and the largest one panics in strings.Repeat.
	DefaultMaxSpaces = 1 << 22
)

// ErrTooLarge is matched by [errors.Is] for every refusal of a package or a
// document for its size.
var ErrTooLarge = errors.New("odf: document too large")

// LimitError says which ceiling a document asked to pass.
type LimitError struct {
	What  string // what is being counted
	Limit int    // how many are allowed
}

func (e *LimitError) Error() string {
	return fmt.Sprintf("odf: more than %d %s", e.Limit, e.What)
}

// Is makes every LimitError an [ErrTooLarge].
func (e *LimitError) Is(target error) bool { return target == ErrTooLarge }

// Options adjusts a parse. The zero value is what [Parse] uses.
type Options struct {
	// MaxCells bounds the cells of all spreadsheet tables together.
	// Zero or less means [DefaultMaxCells].
	MaxCells int
	// MaxSpaces bounds the spaces <text:s> elements expand to.
	// Zero or less means [DefaultMaxSpaces].
	MaxSpaces int
}

// ParseContext is [Parse] with a context and [Options]. The context is looked
// at before each package entry, each block and each table row and cell, and its
// error is returned once it is done. The passes over styles, manifest and
// nesting depth are not interrupted; the package ceilings bound them.
func ParseContext(ctx context.Context, src []byte, opt Options) (*richdoc.Document, error) {
	if opt.MaxCells <= 0 {
		opt.MaxCells = DefaultMaxCells
	}
	if opt.MaxSpaces <= 0 {
		opt.MaxSpaces = DefaultMaxSpaces
	}
	return parse(ctx, src, opt)
}

// takeCells spends rows × width of the cell budget.
func (p *parser) takeCells(rows, width int) error {
	if width == 0 {
		return nil
	}
	// Divided rather than multiplied: rows × width passes 32 bits.
	if rows > p.cellsLeft/width {
		return p.tooManyCells()
	}
	p.cellsLeft -= rows * width
	return nil
}

func (p *parser) tooManyCells() error {
	return &LimitError{What: "table cells in the spreadsheet", Limit: p.opt.MaxCells}
}
