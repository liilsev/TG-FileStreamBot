# FileStreamBot admin panel setup

The Telegram admin commands are restricted to Telegram user ID `6249293492`.

## 1. Deploy the FileStreamBot Cloudflare Worker

The replacement Worker source is in `cloudflare/worker.js`. In Cloudflare, open Workers & Pages → `tg-filestreambot` → Edit Code, replace the editor contents with this file, and Deploy.

Keep the existing KV binding named `BOT2_M3U`. Keep the existing `M3U_SECRET` value unchanged.

Add a new Worker secret named `M3U_ADMIN_SECRET`. Generate a long random value and do not put it in GitHub or Telegram messages.

The Worker exposes:
- `GET /admin` — authenticated list of M3U entries.
- `POST /admin` with `{"action":"delete","id":"..."}` — delete one entry.
- `POST /admin` with `{"action":"clear"}` — clear all entries.

The existing `/update` and `/playlist.m3u` routes remain available.

## 2. Configure the ReelRelay Worker

The ReelRelay Worker source now has the protected `/admin/catalog` endpoint. Add a Worker secret named `CATALOG_ADMIN_SECRET` with a separate long random value, then deploy the Worker.

## 3. Configure FileStreamBot in Railway

Add these variables to the FileStreamBot service:

- `M3U_ADMIN_URL=https://tg-filestreambot.liilsev.workers.dev/admin`
- `M3U_ADMIN_SECRET=<same value as M3U_ADMIN_SECRET on the FileStreamBot Worker>`
- `CATALOG_ADMIN_URL=https://<your-ReelRelay-Worker-host>/admin/catalog`
- `CATALOG_ADMIN_SECRET=<same value as CATALOG_ADMIN_SECRET on the ReelRelay Worker>`

Do not reuse the M3U and catalog secrets. Restart/redeploy the Railway service after adding variables.

## 4. Telegram commands

- `/manage` — show admin commands.
- `/m3u` — list saved M3U entries.
- `/m3udelete ID` then `/m3uconfirm ID` — delete one M3U entry.
- `/m3uclear` then `/m3uclearconfirm` — clear M3U.
- `/catalog` — list ReelRelay catalog entries.
- `/catalogdelete ID` then `/catalogconfirm ID` — delete one catalog entry.
- `/catalogclear` then `/catalogclearconfirm` — clear catalog.
- `/clearboth` then `/clearbothconfirm` — clear both stores.

Confirmation commands only work for a matching request made within the previous two minutes. The bot checks both the Telegram user ID and private chat ID.

## Important

The GitHub commits do not automatically prove that Cloudflare or Railway deployed the changes. The Worker source must be deployed in Cloudflare, and the Railway variables must be added before the commands can call the admin APIs.
