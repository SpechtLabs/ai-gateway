// Serves the mock API over HTTP.
import { createServer, type IncomingMessage, type Server } from "node:http";
import { createMock } from "./api.ts";

async function readBody(incoming: IncomingMessage): Promise<Record<string, unknown>> {
  const chunks: Buffer[] = [];
  for await (const chunk of incoming) chunks.push(chunk);
  return chunks.length ? JSON.parse(Buffer.concat(chunks).toString("utf8")) : {};
}

export function startMock(port: number): Server {
  const mock = createMock();

  const server = createServer(async (incoming, outgoing) => {
    const url = new URL(incoming.url ?? "/", "http://localhost");
    if (url.pathname === "/auth/login" || url.pathname === "/auth/logout") {
      // Signing out only sets the state, and signing in ends it.
      const signedOut = url.pathname === "/auth/logout";
      const wanted = url.searchParams.get("return") ?? "/";
      outgoing.writeHead(signedOut ? 204 : 302, {
        "Set-Cookie": `mock_signed_out=${signedOut ? "1" : "0"}; Path=/; SameSite=Lax`,
        ...(signedOut ? {} : { Location: /^\/(?![/\\])/.test(wanted) ? wanted : "/" }),
      });
      outgoing.end();
      return;
    }

    if (url.pathname === "/auth/mock-program") {
      // Stands for the page a real program shows on this computer once it has its answer.
      const allowed = url.searchParams.get("result") === "allowed";
      const program = (url.searchParams.get("program") ?? "The program").replace(/[<>&"]/g, "");
      outgoing.writeHead(200, { "Content-Type": "text/html; charset=utf-8" });
      outgoing.end(
        `<!doctype html><title>${program}</title><body style="font:16px system-ui;margin:4rem auto;max-width:32rem">` +
          `<h1>${program}</h1><p>${allowed ? "Signed in. You can close this tab." : "The sign-in was turned down."}</p>` +
          `<p><small>This page stands for the program in the mock. <a href="/ui/tools">Back to the gateway</a></small></p>`,
      );
      return;
    }

    const cookies = Object.fromEntries(
      (incoming.headers.cookie ?? "").split("; ").map((pair) => pair.split("=").map(decodeURIComponent)),
    );
    const { status, body } = mock({
      method: incoming.method ?? "GET",
      url,
      cookies,
      csrf: incoming.headers["x-aigw-csrf"] === "1",
      body: await readBody(incoming),
    });
    await new Promise((resolve) => setTimeout(resolve, Number(cookies.mock_delay) || 0));
    outgoing.writeHead(body === undefined ? 204 : status, { "Content-Type": "application/json" });
    outgoing.end(body === undefined ? undefined : JSON.stringify(body));
  });

  return server.listen(port, "127.0.0.1");
}

if (import.meta.main) startMock(Number(process.env.MOCK_PORT) || 4101);
