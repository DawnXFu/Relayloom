import logoUrl from '../../assets/logo.png';

export function RelayloomLogo({ size = 32, decorative = false }: { size?: number; decorative?: boolean }) {
  return (
    <img
      className="brand-logo"
      src={logoUrl}
      width={size}
      height={size}
      alt={decorative ? '' : 'Relayloom'}
      draggable={false}
    />
  );
}
