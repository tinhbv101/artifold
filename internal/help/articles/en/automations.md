# Automations

Set up “when … then …” rules and let Artifold do repeated work for you.

## Create a rule

1. Open **Settings** and click **Automations**.
2. Enter a **Rule name** and choose a page or workspace under **Applies to**.
3. Choose an **Event**, for example **Form answer received**, **Card moved** or **On a schedule**.
4. Add conditions if you need them.
5. Choose an **Action**, for example **Create a task card**, **Notify people** or **Append a sheet row**.
6. Click **Create rule**.

Text fields can insert values from the event, such as `{{page_title}}`, `{{actor_name}}` or `{{answer_1}}`.

## Check a rule

Open the rule and look at the **Run log**. It is kept for 30 days.

## Good to know

- A rule runs as you. If you lose access, it pauses by itself.
- Changes made by a rule do not start other rules.
- Each rule runs at most 50 times an hour.
- Rules made by Claude or an API key keep running after you revoke the key. Delete them when you no longer need them.
