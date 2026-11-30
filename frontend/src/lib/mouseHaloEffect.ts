import { useEffect, useRef, useState } from "react";

// Halo effect configuration
const HALO_CONFIG = {
  // Size of the halo in pixels
  size: 80,
  // Glow intensity
  opacity: 0.3,
  // Smoothness of movement
  ease: 0.15,
  // Color (uses the accent color from tokens)
  color: "var(--accent)",
};

// Create the halo element and track positions
export function useMouseHalo(enabled: boolean) {
  // Track mouse position via ref (no re-renders on mousemove)
  const mouse = useRef({ x: 0, y: 0 });

  // Halo element ref
  const halo = useRef<HTMLDivElement | null>(null);

  // State to control visibility
  const [showHalo, setShowHalo] = useState(false);

  // Initialize halo element on mount
  useEffect(() => {
    const element = document.createElement("div");
    element.style.position = "fixed";
    element.style.pointerEvents = "none";
    element.style.zIndex = "9999";
    element.style.width = `${HALO_CONFIG.size}px`;
    element.style.height = `${HALO_CONFIG.size}px`;
    element.style.borderRadius = "50%";
    element.style.background = `radial-gradient(circle, ${HALO_CONFIG.color} 0%, transparent 70%)`;
    element.style.opacity = String(HALO_CONFIG.opacity);
    element.style.transform = "translate(-50%, -50%)";
    element.style.transition = "opacity 0.2s ease-out, transform 0.1s ease-out";
    document.body.appendChild(element);
    halo.current = element;

    // Set initial visibility based on enabled prop
    setShowHalo(enabled);

    // Cleanup on unmount
    return () => {
      document.body.removeChild(element);
    };
  }, [enabled]);

  // Track mouse movement via ref
  useEffect(() => {
    const handleMouseMove = (e: MouseEvent) => {
      mouse.current = { x: e.clientX, y: e.clientY };
    };

    window.addEventListener("mousemove", handleMouseMove);
    return () => window.removeEventListener("mousemove", handleMouseMove);
  }, []);

  // Smooth animation loop to update halo position
  useEffect(() => {
    // Immediately exit if halo is not shown
    if (!showHalo) {
      return;
    }

    let raf: number;
    const updateHaloPosition = () => {
      if (halo.current && showHalo) {
        const targetX = mouse.current.x;
        const targetY = mouse.current.y;

        // Smoothly move towards target
        const currentX = halo.current.getAttribute("data-x")
          ? parseFloat(halo.current.getAttribute("data-x")!)
          : targetX;
        const currentY = halo.current.getAttribute("data-y")
          ? parseFloat(halo.current.getAttribute("data-y")!)
          : targetY;

        const smoothedX = currentX + (targetX - currentX) * HALO_CONFIG.ease;
        const smoothedY = currentY + (targetY - currentY) * HALO_CONFIG.ease;

        halo.current.style.left = `${smoothedX}px`;
        halo.current.style.top = `${smoothedY}px`;

        // Store current position for next frame
        halo.current.setAttribute("data-x", smoothedX.toString());
        halo.current.setAttribute("data-y", smoothedY.toString());
      }

      if (showHalo) {
        raf = requestAnimationFrame(updateHaloPosition);
      }
    };

    // Initial run only if halo is shown
    if (showHalo) {
      updateHaloPosition();
    }

    // Set up the animation loop - only runs when showHalo is true
    const tick = () => {
      if (!showHalo) return;
      updateHaloPosition();
      raf = requestAnimationFrame(tick);
    };
    raf = requestAnimationFrame(tick);

    // Cleanup on dependency change (including when enabled becomes false)
    return () => {
      cancelAnimationFrame(raf);
    };
    // Dependencies: showHalo and mouse - when either changes, effect re-runs
  }, [showHalo, mouse]);
}