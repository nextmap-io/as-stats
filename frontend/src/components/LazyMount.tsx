import { useEffect, useRef, useState, type ReactNode } from "react"

/**
 * LazyMount renders `children` only once its placeholder comes near the
 * viewport (IntersectionObserver, `rootMargin` ahead), then keeps them
 * mounted. Pages with dozens of charts mount the few on screen first instead
 * of laying out all of them up front. Without IntersectionObserver (old
 * browsers, jsdom) it renders immediately.
 */
export function LazyMount({
  height,
  rootMargin = "600px 0px",
  children,
}: {
  /** Placeholder height in px, ideally the rendered height (no layout jump). */
  height: number
  rootMargin?: string
  children: ReactNode
}) {
  const ref = useRef<HTMLDivElement>(null)
  const [visible, setVisible] = useState(() => typeof IntersectionObserver === "undefined")

  useEffect(() => {
    if (visible) return
    const el = ref.current
    if (!el) return
    const io = new IntersectionObserver(
      (entries) => {
        if (entries.some((e) => e.isIntersecting)) {
          setVisible(true)
          io.disconnect()
        }
      },
      { rootMargin },
    )
    io.observe(el)
    return () => io.disconnect()
  }, [visible, rootMargin])

  if (visible) return <>{children}</>
  return <div ref={ref} style={{ height }} aria-hidden className="rounded-sm bg-muted/40" />
}
