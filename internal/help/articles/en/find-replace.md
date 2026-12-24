# Find and replace in a page

Works in documents and spreadsheets. Everyone who can open the page can search it, including visitors with a public link. Only people who can edit can replace.

## Find

1. Press Ctrl+F (Cmd+F on a Mac) while the cursor is in the page, or press **Search** in the toolbar. On a phone, use the button.
2. Type what you are looking for. The number of matches shows next to the box.
3. Press Enter for the next match, Shift+Enter for the previous one, and Esc to close.

- **Ignore accents** is on at first: `ma` also finds “mã” and “má”, and `d` also finds “đ”.
- **Match case** and **Whole words** narrow the results.
- A folded section opens when you go to a match inside it.
- To use the browser's own search, press Ctrl+F once more while the cursor is in the search box.

## Replace

1. In the search panel, press **Replace** and type the new text in **Replace with**.
2. Look through the list of matches. Untick the ones you want to keep.
3. Press **Replace all**, or **Replace this one** to go one by one.

- Accents always have to match when you replace: searching for `ma` does not replace “mã”.
- The new text takes the format of the first character it replaces.
- A match that someone else just changed is kept, and you are told how many there were.
- **Undo** takes back every match at once. Matches that someone else edited afterwards stay as they are.

## In documents

- In suggestion mode, or when you may only suggest, each replacement becomes a suggestion. Table cells do not take suggestions, so they are left out.
- Text in a block shared from another page is found, but has to be edited on its source page.
- Text inside a pending suggestion is not replaced.

## In spreadsheets

- Choose where to search: **This sheet**, **All sheets** or **Selected cells**.
- Search looks at the text and numbers you see in the cells. Turn on **Search formulas** to find and replace inside formulas.
- A number stays a number. If the result would no longer be a number, the cell is left as it was. Dates are left as they were too.
- Protected cells that you may not edit are left out.
- If someone else just edited any cell in the same row, that row may be left out. Search again and replace the rest.
