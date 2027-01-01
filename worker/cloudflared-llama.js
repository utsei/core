// Cloudflare Worker for Utsei AI chat.
// Bind Workers AI as `AI` and set secret `AI_WORKER_KEY` in Cloudflare Workers.
export default {
  async fetch(request, env) {
    const workerKey = env.AI_WORKER_KEY;
    if (!workerKey) {
      return json({ error: "AI not configured: set AI_WORKER_KEY" }, 500);
    }

    const token = request.headers.get("x-token");
    if (token !== workerKey) {
      return json({ error: "Unauthorized" }, 401);
    }

    if (request.method !== "POST") {
      return json({ error: "Method not allowed" }, 405);
    }

    let body;
    try {
      body = await request.json();
    } catch {
      return json({ error: "invalid JSON body" }, 400);
    }

    const messages = body.messages || [
      { role: "user", content: body.prompt || "Hello" },
    ];

    const model =
      body.model || env.AI_MODEL || "@cf/meta/llama-3.2-11b-vision-instruct";

    try {
      const response = await env.AI.run(model, {
        messages,
        max_tokens: body.max_tokens ?? 4096,
        temperature: body.temperature ?? 0.7,
        ...(body.top_p !== undefined ? { top_p: body.top_p } : {}),
      });

      return Response.json(response);
    } catch (err) {
      return json(
        { error: "AI Generation Failed", details: err.message },
        500
      );
    }
  },
};

function json(data, status = 200) {
  return new Response(JSON.stringify(data), {
    status,
    headers: { "Content-Type": "application/json" },
  });
}
