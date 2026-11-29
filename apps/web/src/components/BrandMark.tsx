export function BrandMark({ size = 28 }: { size?: number }) {
  return (
    <svg
      width={size}
      height={size}
      viewBox="0 0 32 32"
      fill="none"
      xmlns="http://www.w3.org/2000/svg"
      aria-hidden="true"
      className="shrink-0"
    >
      <defs>
        <linearGradient id="rv-mark-bg" x1="2" y1="2" x2="30" y2="30" gradientUnits="userSpaceOnUse">
          <stop offset="0%" stopColor="#1E293B" />
          <stop offset="100%" stopColor="#09090B" />
        </linearGradient>
        <linearGradient id="rv-mark-accent" x1="7" y1="7" x2="25" y2="25" gradientUnits="userSpaceOnUse">
          <stop offset="0%" stopColor="#38BDF8" />
          <stop offset="100%" stopColor="#818CF8" />
        </linearGradient>
      </defs>
      <rect x="1" y="1" width="30" height="30" rx="8" fill="url(#rv-mark-bg)" stroke="rgba(255,255,255,0.14)" strokeWidth="1" />
      {/* Back memory layer */}
      <rect x="7" y="7" width="13" height="10" rx="2.5" stroke="rgba(255,255,255,0.3)" strokeWidth="1.4" />
      {/* Front active memory vault layer */}
      <rect x="11.5" y="12" width="13.5" height="12.5" rx="3" fill="rgba(9,9,11,0.75)" stroke="url(#rv-mark-accent)" strokeWidth="1.6" />
      {/* Precision search/anchor dot */}
      <circle cx="18.25" cy="18.25" r="2.25" fill="#38BDF8" />
    </svg>
  );
}
