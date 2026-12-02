import { defineConfig } from "vite";
import { fileURLToPath } from "node:url";
import react from "@vitejs/plugin-react";
import tailwindcss from "@tailwindcss/vite";
import wails from "@wailsio/runtime/plugins/vite";

// https://vitejs.dev/config/
export default defineConfig({
  resolve: {
    alias: { "@": fileURLToPath(new URL("./src", import.meta.url)) },
    // 仓库根目录若意外出现第二套 node_modules，依赖会解析到不同 React 副本，
    // 导致 useRef 等 hook 的 dispatcher 为 null。强制所有 react 导入走前端根目录这一份。
    dedupe: ["react", "react-dom"],
  },
  build: { emptyOutDir: true },
  server: {
    host: "127.0.0.1",
    port: Number(process.env.WAILS_VITE_PORT) || 9245,
    strictPort: true,
  },
  plugins: [react(), tailwindcss(), wails("./bindings")],
});
