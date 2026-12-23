# Notion data in HTML pages

Your HTML page can read the latest data from a Notion database.

## Connect Notion

1. In Notion, create an internal integration, copy its token, and share the database with that integration.
2. In Artifold, open **Settings**, paste the token into **Integration token** and click **Connect**.

## Add a source to a page

1. Open your page, click **More actions** and choose **Data sources**.
2. Give the source a short name and paste the link into **Notion link**.
3. Click **Add source**.

The code in your page reads the source by that name. Data is cached for 60 seconds, up to 2,000 rows.

> People with the public link do not see Notion data.
