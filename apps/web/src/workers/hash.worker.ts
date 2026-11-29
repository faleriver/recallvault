/// <reference lib="webworker" />

interface HashRequest {
  id: string;
  file: File;
}

interface HashResponse {
  id: string;
  sha256Hex?: string;
  error?: string;
}

self.onmessage = async (event: MessageEvent<HashRequest>) => {
  const { id, file } = event.data;
  try {
    const buffer = await file.arrayBuffer();
    const digest = await crypto.subtle.digest("SHA-256", buffer);
    const bytes = new Uint8Array(digest);
    let hex = "";
    for (let i = 0; i < bytes.length; i++) {
      hex += bytes[i].toString(16).padStart(2, "0");
    }
    const reply: HashResponse = { id, sha256Hex: hex };
    self.postMessage(reply);
  } catch (err) {
    const reply: HashResponse = {
      id,
      error: err instanceof Error ? err.message : "SHA-256 hashing failed",
    };
    self.postMessage(reply);
  }
};
