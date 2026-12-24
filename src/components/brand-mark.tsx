import { cn } from "@/lib/cn";

/** Vitae's "V" mark, as in src/app/icon.svg, in the primary colours, so it turns light in the dark scheme. Decorative: put the name next to it. */
export function BrandMark({ className }: { className?: string }) {
  return (
    <svg viewBox="0 0 64 64" aria-hidden="true" className={cn("size-8 shrink-0", className)}>
      <rect width="64" height="64" rx="14.08" className="fill-primary" />
      <path
        className="fill-on-primary"
        d="M10 13h17v4l-4 1 10 26 10-26-5-1v-4h16v4l-5 2-14 33h-6L15 19l-5-2Z"
      />
    </svg>
  );
}
