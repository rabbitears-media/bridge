import react from "@vitejs/plugin-react";
import { defineConfig } from "vite";

// One ES module, React bundled in, for the Rabbit Ears admin to import. It ships no CSS: the
// admin's classes style it.
export default defineConfig({
  plugins: [react()],
  define: { "process.env.NODE_ENV": '"production"' },
  build: {
    lib: { entry: "src/main.tsx", formats: ["es"], fileName: "admin" },
    outDir: "dist",
    emptyOutDir: true,
  },
});
