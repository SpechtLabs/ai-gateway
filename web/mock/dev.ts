// Runs the UI on port 4100 with the mock API behind it on port 4101.
import { spawn } from "node:child_process";
import { startMock } from "./server.ts";

const mockPort = 4101;
const server = startMock(mockPort);

server.on("error", (cause) => {
  console.error(`The mock API can't use port ${mockPort}: ${cause.message}`);
  console.error("Stop the other program on that port, such as an earlier dev server.");
  process.exit(1);
});

server.on("listening", () => {
  const next = spawn("next", ["dev", "--port", "4100", "--hostname", "127.0.0.1"], {
    stdio: "inherit",
    env: { ...process.env, NEXT_TELEMETRY_DISABLED: "1", AIGW_API: `http://127.0.0.1:${mockPort}` },
  });
  next.on("exit", (code) => process.exit(code ?? 0));
  for (const signal of ["SIGINT", "SIGTERM", "SIGHUP"] as const) process.on(signal, () => next.kill(signal));
});
