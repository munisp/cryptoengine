import { defineConfig } from "vite";
import react from "@vitejs/plugin-react";
import { VitePWA } from "vite-plugin-pwa";
import { nodePolyfills } from "vite-plugin-node-polyfills";

export default defineConfig({
  plugins: [
    nodePolyfills({
      include: ["buffer", "events", "process", "stream", "string_decoder", "util"],
      globals: { Buffer: true, global: true, process: true }
    }),
    react(),
    VitePWA({
      registerType: "autoUpdate",
      includeAssets: ["icons/icon-192.png", "icons/icon-512.png", "icons/maskable-512.png"],
      manifest: {
        name: "Anytime OSS Wallet",
        short_name: "Anytime",
        description: "Sandbox cash, self-custody wallet, and stablecoin conversion dashboard.",
        theme_color: "#033399",
        background_color: "#fafafb",
        display: "standalone",
        start_url: "/",
        scope: "/",
        icons: [
          { src: "/icons/icon-192.png", sizes: "192x192", type: "image/png" },
          { src: "/icons/icon-512.png", sizes: "512x512", type: "image/png" },
          { src: "/icons/maskable-512.png", sizes: "512x512", type: "image/png", purpose: "maskable" }
        ]
      },
      workbox: {
        globPatterns: ["**/*.{js,css,png,svg,woff,woff2}"],
        runtimeCaching: [
          {
            urlPattern: ({ request }) => request.mode === "navigate",
            handler: "NetworkFirst",
            options: { cacheName: "anytime-navigations", networkTimeoutSeconds: 3 }
          },
          {
            urlPattern: ({ url }) => url.pathname.startsWith("/v1/"),
            handler: "NetworkOnly",
            options: { cacheName: "anytime-api" }
          }
        ]
      }
    })
  ],
  server: {
    port: 3000,
    proxy: {
      "/v1": { target: "http://127.0.0.1:4000", ws: true },
      "/health": "http://127.0.0.1:4000"
    }
  },
  preview: {
    proxy: {
      "/v1": { target: "http://127.0.0.1:4000", ws: true },
      "/health": "http://127.0.0.1:4000"
    }
  }
});
