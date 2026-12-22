export function LogoMark({ size = 18 }: { size?: number }) {
  return (
    <svg width={size} height={size} viewBox="0 0 18 18" aria-hidden="true">
      <rect x="0" y="0" width="8" height="8" rx="1.5" fill="#fb923c" />
      <rect x="10" y="0" width="8" height="8" rx="1.5" fill="#9a3412" />
      <rect x="0" y="10" width="8" height="8" rx="1.5" fill="#9a3412" />
      <rect x="10" y="10" width="8" height="8" rx="1.5" fill="#fb923c" />
    </svg>
  );
}
