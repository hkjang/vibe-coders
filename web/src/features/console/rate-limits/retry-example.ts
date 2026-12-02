/** A retry loop that honours `Retry-After`; the key comes from the environment, never from the page. */
export const retryExample = `import os, time, requests

def chat(payload, attempts=5):
    for attempt in range(attempts):
        response = requests.post(
            os.environ["GATEWAY_URL"] + "/v1/chat/completions",
            headers={"Authorization": "Bearer " + os.environ["GATEWAY_API_KEY"]},
            json=payload,
            timeout=60,
        )
        if response.status_code != 429:
            response.raise_for_status()
            return response.json()
        # Wait as long as the server asks; fall back to exponential backoff.
        wait = float(response.headers.get("Retry-After", 2 ** attempt))
        time.sleep(min(wait, 60))
    raise RuntimeError("rate limited: retries exhausted")
`;
