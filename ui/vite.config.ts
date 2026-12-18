import { defineConfig } from "vitest/config";
import react from "@vitejs/plugin-react";
import tailwindcss from "@tailwindcss/vite";

export default defineConfig({
  plugins: [react(), tailwindcss()],
  build: {
    outDir: "../backend/web/dist",
    // ship empties the dir but for its .gitkeep before the build; vite's own
    // emptying would take the .gitkeep with it.
    emptyOutDir: false,
  },
  server: { proxy: { "/api": "http://localhost:8080" } },
  test: {
    // Components render into a real DOM, so handlers, effects and state are
    // reachable from unit tests instead of being frozen at their initial markup
    // by a string renderer.
    environment: "jsdom",
    globals: true,
    setupFiles: ["./src/test/setup.ts"],
    // Tests assert local dates and times: the same zone on every machine.
    env: { TZ: "Europe/Zurich" },
    // Hang guards. testTimeout stays above asyncUtilTimeout (src/test/setup.ts),
    // so a stuck waitFor reports its own error first.
    testTimeout: 60_000,
    hookTimeout: 60_000,
    bail: 10, // a broken UI costs a 30 s wait per test
    coverage: {
      provider: "v8",
      // lcov is what ship check reads (the UI floor and the patch gate);
      // text-summary is for whoever reads the log.
      reporter: ["text-summary", "lcov"],
      // ship resolves coverage artifacts from the repo root, so the report
      // lands outside ui/.
      reportsDirectory: "../coverage/ui",
      include: ["src/**/*.{ts,tsx}"],
      exclude: [
        // Entrypoint: mounts the app into the DOM and does nothing else, so
        // there is no behaviour here for a unit test to assert.
        "src/main.tsx",
        "src/**/*.d.ts",
        // Test infrastructure, not product code, so it must not score itself:
        // the React hook harness and the vitest setup file.
        "src/testHooks.ts",
        "src/test/**",
        "**/*.test.*",
      ],
      // No thresholds block on purpose: ship holds the floor, and a second
      // definition here would drift from it.
    },
  },
});
