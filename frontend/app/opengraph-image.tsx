import { ImageResponse } from 'next/og';
import { AUTHOR } from '@/lib/author';

// The picture shown when a link to the site is shared.
export const alt = 'Tessera: each chain checks the other. Nobody to trust in between.';
export const size = { width: 1200, height: 630 };
export const contentType = 'image/png';

const tile = (background: string) => <div style={{ width: 40, height: 40, borderRadius: 8, background }} />;

export default function OpenGraphImage() {
  return new ImageResponse(
    (
      <div
        style={{
          width: '100%', height: '100%', display: 'flex', flexDirection: 'column', justifyContent: 'space-between',
          padding: 72, background: '#0c0a09', color: '#f5f5f4',
        }}
      >
        <div style={{ display: 'flex', alignItems: 'center', gap: 28, fontSize: 48 }}>
          <div style={{ display: 'flex', flexWrap: 'wrap', width: 90, height: 90, gap: 10 }}>
            {tile('#fb923c')}
            {tile('#9a3412')}
            {tile('#9a3412')}
            {tile('#fb923c')}
          </div>
          Tessera
        </div>
        <div style={{ display: 'flex', flexDirection: 'column', fontSize: 76, lineHeight: 1.15, letterSpacing: -2 }}>
          <span>Each chain checks the other.</span>
          <span style={{ color: '#a8a29e' }}>Nobody to trust in between.</span>
        </div>
        <div style={{ display: 'flex', justifyContent: 'space-between', fontSize: 28, color: '#a8a29e' }}>
          <span>Messages between Ethereum and Cosmos, on testnets</span>
          <span style={{ color: '#fb923c' }}>{AUTHOR.name}</span>
        </div>
      </div>
    ),
    size,
  );
}
