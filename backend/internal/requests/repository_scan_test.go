package requests

import (
	"fmt"
	"strings"
	"testing"
)

type countingScanner struct {
	expectedCols int
	gotCols      int
}

func (c *countingScanner) Scan(dest ...any) error {
	c.gotCols = len(dest)
	if c.gotCols != c.expectedCols {
		return fmt.Errorf("number of field descriptions must equal number of destinations, got %d and %d", c.expectedCols, c.gotCols)
	}
	return nil
}

func TestRepositoryRowScanners_MatchQueryColumnCounts(t *testing.T) {
	// Count top-level SELECT expressions in lockRequestForUpdateQuery (between SELECT and FROM).
	selectIdx := strings.Index(lockRequestForUpdateQuery, "SELECT")
	fromIdx := strings.Index(lockRequestForUpdateQuery, "FROM requests")
	if selectIdx == -1 || fromIdx == -1 || fromIdx <= selectIdx {
		t.Fatalf("unexpected lockRequestForUpdateQuery structure")
	}
	colsBlock := strings.TrimSpace(lockRequestForUpdateQuery[selectIdx+len("SELECT") : fromIdx])
	lockedColCount := len(strings.Split(colsBlock, ","))

	lockedScanner := &countingScanner{expectedCols: lockedColCount}
	if _, err := scanLockedRequestRow(lockedScanner); err != nil {
		t.Fatalf("scanLockedRequestRow mismatch: %v", err)
	}
	if lockedScanner.gotCols != 14 {
		t.Fatalf("expected 14 columns in lockRequestForUpdateQuery, got %d", lockedScanner.gotCols)
	}

	// scanRequestRow covers the 18 joined projection columns in List and GetByID.
	joinedScanner := &countingScanner{expectedCols: 18}
	if _, err := scanRequestRow(joinedScanner); err != nil {
		t.Fatalf("scanRequestRow mismatch: %v", err)
	}

	// scanRequestCommentRow covers the 11 joined projection columns in selectRequestCommentsQuery.
	commentScanner := &countingScanner{expectedCols: 11}
	if _, err := scanRequestCommentRow(commentScanner); err != nil {
		t.Fatalf("scanRequestCommentRow mismatch: %v", err)
	}

	// Verify lockCommentForUpdateQuery column count matches scanLockedCommentRow (3 columns).
	cSelectIdx := strings.Index(lockCommentForUpdateQuery, "SELECT")
	cFromIdx := strings.Index(lockCommentForUpdateQuery, "FROM request_comments")
	if cSelectIdx == -1 || cFromIdx == -1 || cFromIdx <= cSelectIdx {
		t.Fatalf("unexpected lockCommentForUpdateQuery structure")
	}
	cColsBlock := strings.TrimSpace(lockCommentForUpdateQuery[cSelectIdx+len("SELECT") : cFromIdx])
	lockedCommentColCount := len(strings.Split(cColsBlock, ","))

	lockedCommentScanner := &countingScanner{expectedCols: lockedCommentColCount}
	if _, _, _, err := scanLockedCommentRow(lockedCommentScanner); err != nil {
		t.Fatalf("scanLockedCommentRow mismatch: %v", err)
	}
	if lockedCommentScanner.gotCols != 3 {
		t.Fatalf("expected 3 columns in lockCommentForUpdateQuery, got %d", lockedCommentScanner.gotCols)
	}
}
