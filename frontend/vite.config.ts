import { defineConfig } from "vite";
import react from "@vitejs/plugin-react";
import tailwindcss from "@tailwindcss/vite";
import pkg from "./package.json";

// Dev/preview proxy: the SPA talks to central over /api (same-origin in
// production behind the nginx reverse proxy). Target: the acceptance VPS.
const CENTRAL = process.env.VESPER_CENTRAL ?? "http://203.0.113.10:8080";

export default defineConfig({
  plugins: [react(), tailwindcss()],
  define: {
    __VESPER_VERSION__: JSON.stringify(pkg.version),
  },
  server: {
    port: 5173,
    proxy: {
      "/api": { target: CENTRAL, changeOrigin: true, ws: true },
    },
  },
  preview: {
    port: 4173,
    proxy: {
      "/api": { target: CENTRAL, changeOrigin: true, ws: true },
    },
  },
});