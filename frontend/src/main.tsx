import React from "react";
import ReactDOM from "react-dom/client";
import App from "@/app/App";
import { TrayPanel } from "@/components/TrayPanel";
import { ErrorBoundary } from "@/components/ErrorBoundary";
import "@/styles/globals.css";

// 托盘弹窗与主窗口共用同一份打包产物；?tray=1 时只挂载轻量面板。
const isTrayPanel = new URLSearchParams(window.location.search).has("tray");

ReactDOM.createRoot(document.getElementById("root") as HTMLElement).render(
  <React.StrictMode>
    <ErrorBoundary>{isTrayPanel ? <TrayPanel /> : <App />}</ErrorBoundary>
  </React.StrictMode>,
);
