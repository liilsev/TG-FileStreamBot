async function readPlaylist(env, prefix) {
  const videos = [];
  let cursor;
  do {
    const page = await env.BOT2_M3U.list({ prefix, cursor });
    const values = await Promise.all(page.keys.map(key => env.BOT2_M3U.get(key.name, "json")));
    videos.push(...values.filter(Boolean));
    cursor = page.list_complete ? undefined : page.cursor;
  } while (cursor);
  return videos;
}

function normalizeGoatedCategory(value) {
  const normalized = String(value || "").trim().toLowerCase().replace(/[ -]+/g, "_");
  if (!normalized) return "short_drama"; // Legacy records stay in the established Short Drama feed.
  if (["series_short_drama", "series_drama", "series_shortdrama"].includes(normalized)) return "series_short_drama";
  if (["short_drama", "drama", "shorts", "short_series"].includes(normalized)) return "short_drama";
  if (["vod", "movie", "movies", "films", "film"].includes(normalized)) return "vod";
  if (["music", "audio", "songs", "song"].includes(normalized)) return "music";
  return normalized;
}

async function admin(request, env, prefix) {
  const secret = env.M3U_ADMIN_SECRET || "";
  if (!secret || request.headers.get("Authorization") !== "Bearer " + secret) {
    return Response.json({ error: "unauthorized" }, { status: 401 });
  }
  if (request.method === "GET") {
    const category = new URL(request.url).searchParams.get("category");
    let entries = await readPlaylist(env, prefix);
    if (category) entries = entries.filter(entry => normalizeGoatedCategory(entry.category) === normalizeGoatedCategory(category));
    return Response.json({ total_entries: entries.length, entries }, { headers: { "Cache-Control": "no-store" } });
  }
  if (request.method !== "POST") return new Response("Method not allowed", { status: 405 });
  let body;
  try { body = await request.json(); } catch { return Response.json({ error: "bad_json" }, { status: 400 }); }
  if (body.action === "delete") {
    const id = typeof body.id === "string" ? body.id : "";
    if (!id) return Response.json({ error: "missing_id" }, { status: 400 });
    const key = prefix + encodeURIComponent(id);
    if (await env.BOT2_M3U.get(key) === null) return Response.json({ error: "not_found" }, { status: 404 });
    await env.BOT2_M3U.delete(key);
    return Response.json({ ok: true, deleted: id });
  }
  if (body.action === "clear_category") {
    const category = body.category;
    if (!["short_drama", "series_short_drama", "vod", "music"].includes(category)) return Response.json({ error: "invalid_category" }, { status: 400 });
    const entries = (await readPlaylist(env, prefix)).filter(entry => normalizeGoatedCategory(entry.category) === normalizeGoatedCategory(category));
    await Promise.all(entries.map(entry => env.BOT2_M3U.delete(prefix + encodeURIComponent(String(entry.id)))));
    return Response.json({ ok: true, deleted: entries.length, category });
  }
  if (body.action === "clear") {
    let cursor, deleted = 0;
    do {
      const page = await env.BOT2_M3U.list({ prefix, cursor });
      await Promise.all(page.keys.map(key => env.BOT2_M3U.delete(key.name)));
      deleted += page.keys.length;
      cursor = page.list_complete ? undefined : page.cursor;
    } while (cursor);
    return Response.json({ ok: true, deleted });
  }
  return Response.json({ error: "unsupported_action" }, { status: 400 });
}

async function writeVideo(request, env, prefix) {
  const secret = env.M3U_ADMIN_SECRET || "";
  if (!secret || request.headers.get("Authorization") !== "Bearer " + secret) return new Response("Unauthorized", { status: 401 });
  let video;
  try { video = await request.json(); } catch { return Response.json({ error: "bad_json" }, { status: 400 }); }
  if (!video.id || !video.title || !video.stream_url || !video.stream_url.startsWith("https://")) {
    return new Response("Invalid video data", { status: 400 });
  }
  if (prefix === "goated:" && !["short_drama", "vod", "music"].includes(video.category)) {
    return Response.json({ error: "invalid_category" }, { status: 400 });
  }
  await env.BOT2_M3U.put(prefix + encodeURIComponent(String(video.id)), JSON.stringify(video));
  return Response.json({ success: true });
}

function m3uAttribute(value) {
  return String(value ?? "").replace(/[\r\n]/g, " ").replace(/&/g, "&amp;").replace(/"/g, "&quot;");
}

function renderPlaylist(videos, groupTitle = "GOATED") {
  const output = ["#EXTM3U"];
  for (const video of videos) {
    const title = String(video.title || "Untitled").replace(/[\r\n]/g, " ");
    const thumbnail = String(video.thumbnail || video.poster || video.tvg_logo || "").trim().replace(/["\r\n]/g, "");
    const description = m3uAttribute(video.description || "");
    const fileName = m3uAttribute(video.file_name || "");
    const mimeType = m3uAttribute(video.mime_type || "");
    const fileSize = Number(video.file_size || 0);
    const logoAttribute = thumbnail ? ` tvg-logo="${m3uAttribute(thumbnail)}"` : "";
    const detailAttributes = ` group-title="${m3uAttribute(groupTitle)}" title="${m3uAttribute(title)}" description="${description}" file-name="${fileName}" file-size="${fileSize}" mime-type="${mimeType}"`;
    output.push(`#EXTINF:-1${logoAttribute}${detailAttributes},${title}`);
    output.push(video.stream_url);
  }
  return new Response(output.join("\n") + "\n", {
    headers: { "Content-Type": "audio/x-mpegurl; charset=utf-8", "Cache-Control": "no-store" },
  });
}

export default {
  async fetch(request, env) {
    const url = new URL(request.url);
    if (url.pathname === "/" && request.method === "GET") return new Response("TG FileStreamBot M3U service online");
    if (url.pathname === "/admin") return admin(request, env, "goated:");
    if (url.pathname === "/update" && request.method === "POST") return writeVideo(request, env, "video:");
    if (url.pathname === "/update/goated" && request.method === "POST") return writeVideo(request, env, "goated:");
    if (url.pathname === "/playlist.m3u" && request.method === "GET") return renderPlaylist(await readPlaylist(env, "video:"), "GOATED Movies");
    if (url.pathname === "/goated.m3u" && request.method === "GET") {
      const all = await readPlaylist(env, "goated:");
      // The established GOATED feed is the Short Drama feed; retain uncategorized legacy entries.
      const shortDrama = all.filter(video => normalizeGoatedCategory(video.category) === "short_drama");
      return renderPlaylist(shortDrama, "GOATED Short Drama");
    }
    if (request.method === "GET" && ["/short-drama.m3u", "/series-short-drama.m3u", "/vod.m3u", "/music.m3u"].includes(url.pathname)) {
      const all = await readPlaylist(env, "goated:");
      const category = url.pathname === "/short-drama.m3u" ? "short_drama" : url.pathname === "/series-short-drama.m3u" ? "series_short_drama" : url.pathname === "/vod.m3u" ? "vod" : "music";
      // Entries created before category support remain visible in the legacy Short Drama feed.
      const filtered = all.filter(video => normalizeGoatedCategory(video.category) === category);
      const group = category === "short_drama" ? "GOATED Short Drama" : category === "series_short_drama" ? "GOATED Series Short Drama" : category === "vod" ? "GOATED VOD" : "GOATED Music";
      return renderPlaylist(filtered, group);
    }
    if (url.pathname === "/goated.json" && request.method === "GET") {
      const entries = await readPlaylist(env, "goated:");
      return Response.json({ total_entries: entries.length, entries }, { headers: { "Cache-Control": "no-store" } });
    }
    return new Response("Not found", { status: 404 });
  },
};
