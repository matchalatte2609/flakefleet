import react from "@vitejs/plugin-react";
import { defineConfig, loadEnv, type ProxyOptions } from "vite";

// The little of Node's streams that is used here. The project has no Node types.
interface Closing {
  complete: boolean;
  on(event: "close", listener: () => void): void;
}
interface Proxy {
  on(event: "proxyRes", listener: (answer: Closing, request: unknown, response: { destroy(): void }) => void): void;
}

export default defineConfig(({ mode }) => {
  // Where /api goes during development: a coordinator by default, or any other
  // server, such as internal/httpapi/fakeserver on http://127.0.0.1:18471.
  const env = loadEnv(mode, ".", "FLAKEFLEET_");
  const proxy: Record<string, ProxyOptions> = {
    "/api": {
      target: env.FLAKEFLEET_API ?? "http://127.0.0.1:8080",
      // Vite's proxy leaves the browser's side open when the server's side
      // breaks off, so an event stream would look alive until the page's
      // silence limit. Break it off too.
      configure: (server) =>
        (server as unknown as Proxy).on("proxyRes", (answer, _request, response) =>
          answer.on("close", () => {
            if (!answer.complete) response.destroy();
          }),
        ),
    },
  };
  return {
    plugins: [react()],
    server: { proxy },
    preview: { proxy },
  };
});
