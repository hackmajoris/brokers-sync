import { useEffect, useLayoutEffect, useRef, useState } from "react"

interface Props {
  text: string
}

const WIDTH = 240
const MARGIN = 16

export function InfoTooltip({ text }: Props) {
  const [open, setOpen] = useState(false)
  const [box, setBox] = useState({ top: 0, left: 0, width: WIDTH })
  const ref = useRef<HTMLSpanElement>(null)

  useLayoutEffect(() => {
    if (!open || !ref.current) return
    const r = ref.current.getBoundingClientRect()
    const vw = document.documentElement.clientWidth
    const width = Math.min(WIDTH, vw - 2 * MARGIN)
    const left = Math.min(Math.max(r.right - width, MARGIN), vw - MARGIN - width)
    setBox({ top: r.bottom + 6, left, width })
  }, [open])

  useEffect(() => {
    if (!open) return
    function onClickOutside(e: MouseEvent) {
      if (ref.current && !ref.current.contains(e.target as Node)) setOpen(false)
    }
    function close() {
      setOpen(false)
    }
    document.addEventListener("mousedown", onClickOutside)
    window.addEventListener("scroll", close, true)
    window.addEventListener("resize", close)
    return () => {
      document.removeEventListener("mousedown", onClickOutside)
      window.removeEventListener("scroll", close, true)
      window.removeEventListener("resize", close)
    }
  }, [open])

  return (
    <span ref={ref} style={{ position: "relative", display: "inline-flex", textTransform: "none" }}>
      <button
        onClick={(e) => {
          e.stopPropagation()
          setOpen((o) => !o)
        }}
        style={{
          width: 13,
          height: 13,
          borderRadius: "50%",
          border: "1px solid var(--text-3)",
          background: "transparent",
          color: "var(--icon)",
          fontSize: 9,
          fontWeight: 700,
          lineHeight: "11px",
          padding: 0,
          cursor: "pointer",
          display: "inline-flex",
          alignItems: "center",
          justifyContent: "center",
        }}
        aria-label="What is this?"
      >
        i
      </button>
      {open && (
        <div
          onClick={(e) => e.stopPropagation()}
          style={{
            position: "fixed",
            top: box.top,
            left: box.left,
            width: box.width,
            background: "var(--tooltip)",
            border: "1px solid var(--border-2)",
            borderRadius: 8,
            padding: "10px 12px",
            fontSize: 11,
            fontWeight: 400,
            letterSpacing: "normal",
            color: "var(--text-2)",
            lineHeight: 1.5,
            whiteSpace: "normal",
            zIndex: 20,
            boxShadow: "0 8px 24px rgba(0,0,0,0.5)",
          }}
        >
          {text}
        </div>
      )}
    </span>
  )
}
