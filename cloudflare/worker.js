export interface Env {
  M3U_SECRET: string;
  M3U_ADMIN_SECRET: string;
  BOT2_M3U: KVNamespace;
}

type Video = { id: string; title: string; stream_url: string };

async function readM3U(env: Env): Promise<Video[]> {
  const videos: Video[] = [];
  let cursor: string | undefined;
  do {
    const page = await env.BOT2_M3U.list({ prefix: "video:", cursor });
    const values = await Promise.all(page.keys.map(key => env.BOT2_M3U.get<Video>(key.name, "json")));
    videos.push(...values.filter((value): value is Video => Boolean(value)));
    cursor = page.list_complete ? undefined : page.cursor;
  } while (cursor);
  return videos;
}

async function admin(request: Request, env: Env): Promise<Response> {
  const secret = env.M3U_ADMIN_SECRET || "";
  if (!secret || request.headers.get("Authorization") !== "Bearer " + secret) {
    return Response.json({ error: "unauthorized" }, { status: 401 });
  }

  if (request.method === "GET") {
    const entries = await readM3U(env);
    return Response.json({ total_entries: entries.length, entries }, {
      headers: { "Cache-Control": "no-store" },
    });
  }

  if (request.method !== "POST") {
    return new Response("Method not allowed", { status: 405 });
  }

  let body: { action?: string; id?: string };
  try {
    body = await request.json() as { action?: string; id?: string };
  } catch {
    return Response.json({ error: "bad_json" }, { status: 400 });
  }

  if (body.action === "delete") {
    const id = typeof body.id === "string" ? body.id : "";
    if (!id) return Response.json({ error: "missing_id" }, { status: 400 });
    const key = "video:" + encodeURIComponent(id);
    const existing = await env.BOT2_M3U.get(key);
    if (existing === null) return Response.json({ error: "not_found" }, { status: 404 });
    await env.BOT2_M3U.delete(key);
    return Response.json({ ok: true, deleted: id });
  }

  if (body.action === "clear") {
    let cursor: string | undefined;
    let deleted = 0;
    do {
      const page = await env.BOT2_M3U.list({ prefix: "video:", cursor });
      await Promise.all(page.keys.map(key => env.BOT2_M3U.delete(key.name)));
      deleted += page.keys.length;
      cursor = page.list_complete ? undefined : page.cursor;
    } while (cursor);
    return Response.json({ ok: true, deleted });
  }

  return Response.json({ error: "unsupported_action" }, { status: 400 });
}

export default {
  async fetch(request: Request, env: Env): Promise<Response> {
    const url = new URL(request.url);

    if (url.pathname === "/" && request.method === "GET") {
      return new Response("TG FileStreamBot M3U service online");
    }

    if (url.pathname === "/admin") {
      return admin(request, env);
    }

    if (url.pathname === "/update" && request.method === "POST") {
      if (request.headers.get("Authorization") !== "Bearer " + env.M3U_SECRET) {
        return new Response("Unauthorized", { status: 401 });
      }

      const video = await request.json() as Video;
      if (!video.id || !video.title || !video.stream_url ||
          !video.stream_url.startsWith("https://")) {
        return new Response("Invalid video data", { status: 400 });
      }

      await env.BOT2_M3U.put(
        `video:${encodeURIComponent(String(video.id))}`,
        JSON.stringify(video)
      );

      return Response.json({ success: true });
    }

    if (url.pathname === "/playlist.m3u" && request.method === "GET") {
      const videos = await readM3U(env);
      const output = ["#EXTM3U"];

      for (const video of videos) {
        const title = String(video.title).replace(/[\r\n]/g, " ");
        output.push(`#EXTINF:-1,${title}`);
        output.push(video.stream_url);
      }

      return new Response(output.join("\n") + "\n", {
        headers: { "Content-Type": "audio/x-mpegurl; charset=utf-8" },
      });
    }

    return new Response("Not found", { status: 404 });
  },
};
