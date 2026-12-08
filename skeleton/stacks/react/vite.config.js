import { defineConfig } from "vite";
import laravel from "laravel-vite-plugin";
import react from "@vitejs/plugin-react";

// laravel-vite-plugin writes public/hot while `npm run dev` runs and builds to
// public/build; Cogwheel's {{vite}} helper reads both. `cogwheel dev` starts Vite.
export default defineConfig({
  plugins: [laravel({ input: ["resources/js/app.jsx"], refresh: false }), react()],
});
