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

async function admin(request, env, prefix) {
  const secret = env.M3U_ADMIN_SECRET || "";
  if (!secret || request.headers.get("Authorization") !== "Bearer " + secret) {
    return Response.json({ error: "unauthorized" }, { status: 401 });
  }

  if (request.method === "GET") {
    const entries = await readPlaylist(env, prefix);
    return Response.json({ total_entries: entries.length, entries }, {
      headers: { "Cache-Control": "no-store" },
    });
  }

  if (request.method !== "POST") {
    return new Response("Method not allowed", { status: 405 });
  }

  let body;
  try {
    body = await request.json();
  } catch {
    return Response.json({ error: "bad_json" }, { status: 400 });
  }

  if (body.action === "delete") {
    const id = typeof body.id === "string" ? body.id : "";
    if (!id) return Response.json({ error: "missing_id" }, { status: 400 });
    const key = prefix + encodeURIComponent(id);
    const existing = await env.BOT2_M3U.get(key);
    if (existing === null) return Response.json({ error: "not_found" }, { status: 404 });
    await env.BOT2_M3U.delete(key);
    return Response.json({ ok: true, deleted: id });
  }

  if (body.action === "clear") {
    let cursor;
    let deleted = 0;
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
  // The publisher uses the same credential already used by /admin.
  const secret = env.M3U_ADMIN_SECRET || "";
  if (!secret || request.headers.get("Authorization") !== "Bearer " + secret) {
    return new Response("Unauthorized", { status: 401 });
  }

  let video;
  try {
    video = await request.json();
  } catch {
    return Response.json({ error: "bad_json" }, { status: 400 });
  }

  if (!video.id || !video.title || !video.stream_url ||
      !video.stream_url.startsWith("https://")) {
    return new Response("Invalid video data", { status: 400 });
  }

  await env.BOT2_M3U.put(
    prefix + encodeURIComponent(String(video.id)),
    JSON.stringify(video)
  );

  return Response.json({ success: true });
}

function m3uAttribute(value) {
  return String(value ?? "")
    .replace(/[\r\n]/g, " ")
    .replace(/&/g, "&amp;")
    .replace(/"/g, "&quot;");
}

function renderPlaylist(videos) {
  const output = ["#EXTM3U"];

  for (const video of videos) {
    const title = String(video.title || "Untitled").replace(/[\r\n]/g, " ");
    const thumbnail = String(video.thumbnail || video.poster || video.tvg_logo || "")
      .trim()
      .replace(/["\r\n]/g, "");
    const description = m3uAttribute(video.description || "");
    const fileName = m3uAttribute(video.file_name || "");
    const mimeType = m3uAttribute(video.mime_type || "");
    const fileSize = Number(video.file_size || 0);

    const logoAttribute = thumbnail ? \` tvg-logo="\${m3uAttribute(thumbnail)}"\` : "";
    const detailAttributes =
      \` group-title="GOATED Movies" title="\${m3uAttribute(title)}" description="\${description}" file-name="\${fileName}" file-size="\${fileSize}" mime-type="\${mimeType}"\`;
    output.push(\`#EXTINF:-1\${logoAttribute}\${detailAttributes},\${title}\`);
    output.push(video.stream_url);
  }

  return new Response(output.join("\n") + "\n", {
    headers: {
      "Content-Type": "audio/x-mpegurl; charset=utf-8",
      "Cache-Control": "no-store",
    },
  });
}

export default {
  async fetch(request, env) {
    const url = new URL(request.url);

    if (url.pathname === "/" && request.method === "GET") {
      return new Response("TG FileStreamBot M3U service online");
    }

    // Admin panel manages the new GOATED playlist only.
    if (url.pathname === "/admin") {
      return admin(request, env, "goated:");
    }

    // Existing publisher endpoint remains available for the original playlist.
    if (url.pathname === "/update" && request.method === "POST") {
      return writeVideo(request, env, "video:");
    }

    // New publisher endpoint writes only to GOATED.
    if (url.pathname === "/update/goated" && request.method === "POST") {
      return writeVideo(request, env, "goated:");
    }

    if (url.pathname === "/playlist.m3u" && request.method === "GET") {
      return renderPlaylist(await readPlaylist(env, "video:"));
    }

    if (url.pathname === "/goated.m3u" && request.method === "GET") {
      return renderPlaylist(await readPlaylist(env, "goated:"));
    }

    // Structured video details for GOATED TV's in-app details screen.
    if (url.pathname === "/goated.json" && request.method === "GET") {
      const entries = await readPlaylist(env, "goated:");
      return Response.json({ total_entries: entries.length, entries }, {
        headers: { "Cache-Control": "no-store" },
      });
    }

    return new Response("Not found", { status: 404 });
  },
};
