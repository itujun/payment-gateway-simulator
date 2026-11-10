import tailwindcss from "@tailwindcss/vite";
import react from "@vitejs/plugin-react";
import { defineConfig } from "vite";
import { fileURLToPath, URL } from "node:url";

// https://vite.dev/config/
export default defineConfig({
  plugins: [react(), tailwindcss()],
  resolve: {
    alias: {
      "@": fileURLToPath(new URL("./src", import.meta.url)),
    },
  },
  server: {
    // Sama dengan Caddy di production: /api/* diteruskan ke Go API,
    // jadi browser selalu memanggil origin yang sama dan tidak perlu CORS.
    proxy: {
      "/api": "http://localhost:8080",
    },
  },
});
