// Example calls for this gateway. Values are placed with JSON.stringify so an
// unusual model name cannot break out of a string literal in the example.

export const apiKeyPlaceholder = "<YOUR_API_KEY>";
/** Public documentation site; outside the gateway, so it may be unreachable in a closed network. */
export const userGuideUrl = "https://hkjang.github.io/vibe-coders/";

export interface DocExamples {
  curl: string;
  python: string;
  node: string;
  models: string;
}

export function docExamples(baseUrl: string, model: string, greeting: string): DocExamples {
  const body = JSON.stringify({ model, messages: [{ role: "user", content: greeting }] }, null, 2);
  // Single quotes inside a single-quoted shell string must be closed and reopened.
  const shellBody = body.replace(/'/gu, `'\\''`);
  return {
    curl: [
      `curl ${baseUrl}/chat/completions \\`,
      `  -H "Authorization: Bearer ${apiKeyPlaceholder}" \\`,
      `  -H "Content-Type: application/json" \\`,
      `  -d '${shellBody}'`,
    ].join("\n"),
    python: [
      "from openai import OpenAI",
      "",
      "client = OpenAI(",
      `    base_url=${JSON.stringify(baseUrl)},`,
      `    api_key=${JSON.stringify(apiKeyPlaceholder)},`,
      ")",
      "",
      "response = client.chat.completions.create(",
      `    model=${JSON.stringify(model)},`,
      `    messages=[{"role": "user", "content": ${JSON.stringify(greeting)}}],`,
      ")",
      "print(response.choices[0].message.content)",
    ].join("\n"),
    node: [
      'import OpenAI from "openai";',
      "",
      "const client = new OpenAI({",
      `  baseURL: ${JSON.stringify(baseUrl)},`,
      `  apiKey: ${JSON.stringify(apiKeyPlaceholder)},`,
      "});",
      "",
      "const response = await client.chat.completions.create({",
      `  model: ${JSON.stringify(model)},`,
      `  messages: [{ role: "user", content: ${JSON.stringify(greeting)} }],`,
      "});",
      "console.log(response.choices[0].message.content);",
    ].join("\n"),
    models: [`curl ${baseUrl}/models \\`, `  -H "Authorization: Bearer ${apiKeyPlaceholder}"`].join("\n"),
  };
}
