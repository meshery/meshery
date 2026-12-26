package display

import (
	"errors"
	"fmt"
	"os"
	"slices"
	"strings"

	"github.com/eiannone/keyboard"
	"github.com/fatih/color"
	"github.com/meshery/meshery/mesheryctl/pkg/utils"
)

var (
	whiteBoardPrinter    = color.New(color.FgHiBlack, color.BgWhite, color.Bold)
	nextPageKeyboardKeys = []keyboard.Key{keyboard.KeyEnter, keyboard.KeyArrowDown, keyboard.KeySpace}
	escapeKeyboardKeys   = []keyboard.Key{keyboard.KeyEsc, keyboard.KeyCtrlC}
)

// listPageHandler creates a pageHandler that displays each fetched page as a table.
func listPageHandler[T any](displayData DisplayDataAsync, processDataFunc listRowBuilder[T]) pageHandler[T] {
	return func(data *T, currentPage int, pgSize int) (bool, error) {
		rows, totalCount := processDataFunc(data)

		// Display the total count and current page
		utils.DisplayCount(displayData.DataType, totalCount)

		if displayData.DisplayCountOnly {
			return false, nil
		}

		if len(rows) > 0 {
			_, _ = whiteBoardPrinter.Fprint(os.Stdout, "Page: ", currentPage+1)
			fmt.Println()
			utils.PrintToTable(displayData.Header, rows, nil)
		}

		if displayData.IsPage || strings.Contains(displayData.UrlPath, "pagesize=all") {
			return false, nil
		}

		// A page can contain only filtered entries. Use the server total to
		// skip it without waiting for a keypress on an empty table.
		if totalCount <= 0 || pgSize <= 0 || int64(currentPage) >= (totalCount-1)/int64(pgSize) {
			return false, nil
		}
		if len(rows) == 0 {
			return utils.IsInteractiveTerminal(), nil
		}

		// Paging on a keypress needs somebody to press the key. Without a
		// terminal the keyboard library below fails on /dev/tty and the command
		// exits non-zero having already printed a perfectly good first page -
		// which is how `mesheryctl connection list` came to fail outright in CI
		// and in any pipeline, as soon as the account held more than one page.
		// Stop after this page instead, and say so, so the output stays usable
		// and the exit status stays honest.
		if !utils.IsInteractiveTerminal() {
			utils.Log.Infof(
				"Showing page %d only: paging through results needs an interactive terminal. Use --page and --pagesize to select a page, or --count for the total.",
				currentPage+1,
			)
			return false, nil
		}

		// Wait for user input to navigate pages
		keysEvents, err := keyboard.GetKeys(10)
		if err != nil {
			return false, err
		}

		defer func() {
			_ = keyboard.Close()
		}()

		event := <-keysEvents
		if event.Err != nil {
			utils.Log.Error(fmt.Errorf("unable to capture keyboard events"))
			return false, event.Err
		}

		if slices.Contains(escapeKeyboardKeys, event.Key) {
			return false, nil
		}

		if slices.Contains(nextPageKeyboardKeys, event.Key) {
			return true, nil
		} else {
			return false, nil
		}
	}
}

// promptPageHandler creates a pageHandler that presents each fetched page as a selection prompt.
func promptPageHandler[T any, R any](displayData DisplayDataAsync, processData promptLabelBuilder[R], extractItem itemExtractor[T, R], selectedItem *R) pageHandler[T] {
	return func(data *T, currentPage int, pgSize int) (bool, error) {
		rows, totalCount := extractItem(data)

		if len(rows) == 0 {
			if currentPage == 0 {
				msg := "no results found"
				if displayData.ErrNotFoundMsg != "" {
					msg = displayData.ErrNotFoundMsg
				}
				return false, utils.ErrNotFound(errors.New(msg))

			}
			return false, ErrNoMoreItems
		}

		// Auto-select the sole match. The test is on totalCount, not on the size
		// of this page: a page can hold one row while further pages hold more
		// (the caller chooses the page size, and --pagesize 1 makes every page
		// look like a single match), and selecting then would act on the first
		// of several candidates as though the search had been unambiguous.
		if totalCount == 1 && len(rows) == 1 && currentPage == 0 {
			*selectedItem = rows[0]
			return false, nil
		}

		// More than one match needs a choice, and a choice needs somebody to
		// make it. Unlike paging there is no sensible non-interactive fallback -
		// picking for the user would act on a resource they did not name - so
		// this is a genuine failure. Say what happened and what to do about it,
		// rather than letting promptui fail on /dev/tty with an error that
		// describes neither.
		if !utils.IsInteractiveTerminal() {
			return false, ErrAmbiguousSelection(totalCount)
		}

		picked, itemSelected, err := SelectFromPagedResults(rows, processData, pgSize, currentPage, totalCount)
		if err != nil {
			return false, err
		}
		if itemSelected {
			*selectedItem = picked
			return false, nil
		}
		return true, nil
	}
}
