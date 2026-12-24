# Advanced sheets

## Pivot table

1. Select a range whose first row holds the headers.
2. Click **Insert**, then **Rollup**.
3. Fill in **Group by row (column, e.g. A)**, **Value column** and **Operation**.
4. Click **Add pivot table**. It updates when the data changes.

## Name a range

Select the range, click **Name**, enter a name and click **Add a name**. Then write `=SUM(Revenue)` instead of the cell address.

## Protect a range

The page owner selects the range, clicks **Data**, then **Protect**, chooses who may edit and confirms. Nobody else can change those cells, not even people who can edit the page.

## Formulas that fill several cells

`FILTER`, `SORT` and `UNIQUE` spill their result into the cells next to them. `SUMIFS`, `COUNTIFS` and `AVERAGEIFS` calculate with several conditions.

## Write a formula with AI

Select a cell, click **AI formula**, describe what you want to calculate and click **Create formula**. You need your own AI key.
