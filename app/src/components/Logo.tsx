// The sippy-cup logo: the pixel wordmark (a straw cup and "sippy"), like
// the other super apps' lettering, colored from the theme. art/preview has
// the options it was picked from. Logo is just the cup, for tight spots.
import React, {useMemo} from 'react';
import Svg, {Rect} from 'react-native-svg';

import {Theme, useTheme} from '../theme';

type Art = string[];

// Tones: o outline, b body, s shine, w bright, a accent, A accent highlight,
// j juice, m muted. '.' is empty.
export const ARTS: Record<string, Art> = {
  straw: [
    '..........aaaa',
    '..........a...',
    '.........aA...',
    '........aA....',
    '...oooooAooo..',
    '..obbbbbAbbbo.',
    '..obsbbbAbbbo.',
    '..obsjjjAjjbo.',
    '..objjjjjjjbo.',
    '...ojjjjjjjo..',
    '...ojjjjjjjo..',
    '....ooooooo...',
  ],
};

// A 3x5 pixel font for the wordmark.
const FONT: Record<string, string[]> = {
  s: ['.ww', 'w..', '.w.', '..w', 'ww.'],
  i: ['w', '.', 'w', 'w', 'w'],
  p: ['ww.', 'w.w', 'ww.', 'w..', 'w..'],
  y: ['w.w', 'w.w', '.w.', '.w.', 'w..'],
  c: ['.ww', 'w..', 'w..', 'w..', '.ww'],
  u: ['w.w', 'w.w', 'w.w', 'w.w', '.ww'],
  '-': ['...', '...', 'www', '...', '...'],
};

function word(text: string): Art {
  const rows = ['', '', '', '', ''];
  [...text].forEach((ch, i) => {
    for (let r = 0; r < 5; r++) rows[r] += (i ? '.' : '') + FONT[ch][r];
  });
  return rows;
}

/** The cup with "sippy" beside it: the logo. text: fewer letters (the intro types them in). */
export function wordmark(cup: Art = ARTS.straw, text = 'sippy'): Art {
  if (!text) return cup;
  const w = word(text);
  const top = Math.max(0, Math.round((cup.length - 5) / 2));
  return cup.map((row, r) => row + '...' + (r >= top && r < top + 5 ? w[r - top] : '.'.repeat(w[0].length)));
}

type RGB = [number, number, number];
const hex = (h: string): RGB => {
  const v = parseInt(h.slice(1), 16);
  return [(v >> 16) & 255, (v >> 8) & 255, v & 255];
};
const toHex = (c: number[]) => '#' + c.map(n => Math.max(0, Math.min(255, Math.round(n))).toString(16).padStart(2, '0')).join('');
const lerp = (a: number[], b: number[], t: number) => a.map((x, i) => x + (b[i] - x) * t);
const isLight = (t: Theme) => {
  const [r, g, b] = hex(t.bg);
  return 0.2126 * r + 0.7152 * g + 0.0722 * b > 128;
};

/** The art's tones in a theme (the same as art/preview's). */
export function tones(t: Theme): Record<string, string> {
  const bg = hex(t.bg);
  const muted = hex(t.textMuted);
  const text = hex(t.text);
  const light = isLight(t);
  const acc = light ? hex(t.primary) : lerp(hex(t.primary), [255, 255, 255], 0.25);
  const body = light ? lerp(muted, bg, 0.45) : lerp(hex(t.border), muted, 0.45);
  return {
    o: toHex(light ? lerp(text, muted, 0.35) : lerp(hex(t.border), bg, 0.2)),
    b: toHex(body),
    s: toHex(lerp(body, text, 0.55)),
    w: toHex(text),
    a: toHex(acc),
    A: toHex(lerp(acc, light ? [0, 0, 0] : [255, 255, 255], 0.3)),
    j: toHex(lerp(acc, body, 0.35)),
    m: toHex(muted),
  };
}

/** Pixel art drawn height px tall. */
export function PixelArt({art, height}: {art: Art; height: number}): React.JSX.Element {
  const t = useTheme();
  const rects = useMemo(() => {
    const tone = tones(t);
    const out: React.ReactElement[] = [];
    art.forEach((row, y) =>
      [...row].forEach((ch, x) => {
        if (ch !== '.' && tone[ch]) out.push(<Rect key={`${x},${y}`} x={x} y={y} width={1.04} height={1.04} fill={tone[ch]} />);
      }),
    );
    return out;
  }, [art, t]);
  const w = Math.max(...art.map(r => r.length));
  const h = art.length;
  return (
    <Svg width={(height * w) / h} height={height} viewBox={`0 0 ${w} ${h}`}>
      {rects}
    </Svg>
  );
}

/** The wordmark's cup on its own. */
export function Logo({height = 28}: {height?: number}): React.JSX.Element {
  return <PixelArt art={ARTS.straw} height={height} />;
}

export function Wordmark({height = 24}: {height?: number}): React.JSX.Element {
  const art = useMemo(() => wordmark(), []);
  return <PixelArt art={art} height={height} />;
}
