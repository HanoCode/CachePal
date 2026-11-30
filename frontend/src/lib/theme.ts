import { useState, useEffect } from "react";

/**
 * Theme hook: light default, dark on toggle. Applies `data-theme` to <html>
 * so the CSS tokens in tokens.css switch.
 */
export function useTheme() {
  const [theme, setTheme] = useState<"light" | "dark">("light");

  useEffect(() => {
    document.documentElement.setAttribute("data-theme", theme);
  }, [theme]);

  const toggle = () => setTheme((t) => (t === "light" ? "dark" : "light"));
  return { theme, toggle };
}
