// A stand-in OpenAI-compatible upstream for guide captures: every model answers a short
// reply with usage, streamed when asked. Usage: node mock_upstream.mjs <port>
import http from "node:http";

const port = Number(process.argv[2] ?? 18791);
const models = ["gpt-4.1-mini", "gpt-4.1", "claude-sonnet-4", "qwen-coder", "text-embedding-3-small"];
const reply =
  "요청하신 함수의 오류 처리를 정리했습니다. 반복되는 검사를 한 곳으로 모으고, 실패 시 원인을 로그에 남기도록 바꿨습니다. 테스트도 함께 추가했습니다.";
let served = 0;

http
  .createServer((req, res) => {
    let body = "";
    req.on("data", (chunk) => (body += chunk));
    req.on("end", () => {
      if (req.url.endsWith("/models")) {
        res.setHeader("Content-Type", "application/json");
        res.end(JSON.stringify({ object: "list", data: models.map((id) => ({ id, object: "model", owned_by: "guide" })) }));
        return;
      }
      let parsed = {};
      try {
        parsed = JSON.parse(body);
      } catch {}
      const model = parsed.model || "gpt-4.1-mini";
      served += 1;
      if (req.url.endsWith("/embeddings")) {
        res.setHeader("Content-Type", "application/json");
        res.end(JSON.stringify({ object: "list", model, data: [{ object: "embedding", index: 0, embedding: [0.01, 0.02, 0.03] }], usage: { prompt_tokens: 24, total_tokens: 24 } }));
        return;
      }
      // A few upstream failures so the logs show what an error looks like.
      if (!parsed.stream && served % 23 === 0) {
        res.statusCode = 503;
        res.setHeader("Content-Type", "application/json");
        res.end(JSON.stringify({ error: { message: "upstream overloaded", type: "server_error" } }));
        return;
      }
      const prompt = Math.max(40, Math.round(JSON.stringify(parsed.messages ?? []).length / 3));
      const completion = 80 + ((served * 37) % 420);
      const delay = 60 + ((served * 53) % 700);
      if (parsed.stream) {
        res.setHeader("Content-Type", "text/event-stream");
        const words = reply.split(" ");
        let i = 0;
        const tick = setInterval(() => {
          if (i < words.length) {
            const chunk = { id: "chatcmpl-guide", object: "chat.completion.chunk", model, choices: [{ index: 0, delta: { content: (i ? " " : "") + words[i] } }] };
            res.write(`data: ${JSON.stringify(chunk)}\n\n`);
            i += 1;
            return;
          }
          clearInterval(tick);
          const done = { id: "chatcmpl-guide", object: "chat.completion.chunk", model, choices: [{ index: 0, delta: {}, finish_reason: "stop" }], usage: { prompt_tokens: prompt, completion_tokens: words.length * 3, total_tokens: prompt + words.length * 3 } };
          res.write(`data: ${JSON.stringify(done)}\n\n`);
          res.end("data: [DONE]\n\n");
        }, 25);
        return;
      }
      setTimeout(() => {
        res.setHeader("Content-Type", "application/json");
        res.end(
          JSON.stringify({
            id: "chatcmpl-guide",
            object: "chat.completion",
            model,
            choices: [{ index: 0, message: { role: "assistant", content: reply }, finish_reason: "stop" }],
            usage: { prompt_tokens: prompt, completion_tokens: completion, total_tokens: prompt + completion },
          }),
        );
      }, delay);
    });
  })
  .listen(port, "127.0.0.1", () => console.log(`mock upstream on ${port}`));
