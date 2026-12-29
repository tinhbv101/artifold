# Databases

A table with typed columns, several views, and a page behind every row.

## Add columns and rows

1. Click **+ Property**, enter a **Property name** and choose a **Property type**: text, number, date, person, single select, relation and so on.
2. Click **+ Row**, then click a cell to fill it in. Numbers are typed the Vietnamese way: `1.500` is one thousand five hundred and `1,5` is one and a half.
3. Open a row to write longer **Content** and to comment.

## Connect two databases

Create a **Relation** property and paste the target database's link. Then create a **Rollup** property to count, sum or average the linked rows.

## Create a view

1. Click the + next to the views (**Add view**) and choose table, Kanban, calendar, gallery or timeline.
2. Turn on **Only me** to keep the view to yourself.
3. Use **Filter & sort** to choose which rows and columns show.

**Search the table** searches every column that is showing.

## Import and download

Click **Import CSV** to add rows from a file separated by commas, semicolons or tabs. One import takes up to 2,000 rows and 100 columns, and you are told when the file is longer.

- Dates can be `25/12/2026` or `2026-12-25`.
- A new column with leading zeros, such as phone numbers, or with numbers over 15 digits is kept as text.
- A new column with numbers that could be thousands or decimals, such as `1,500`, or `1.250` next to `2.375`, is kept as text too. When every such number in the column has three digits after the dot and ends in 0, such as `1.500` and `2.250`, they are read as thousands.
- A value that does not fit its column is left empty, and you are told how many there were. Person and relation columns cannot be filled from a CSV.

To save a copy, click **Download** above the page and choose **Download .csv** or **Download .xlsx**.
