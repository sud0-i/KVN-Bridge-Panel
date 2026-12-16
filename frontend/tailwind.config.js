/** @type {import('tailwindcss').Config} */
export default {
  content: [
    "./index.html",
    "./src/**/*.{vue,js,ts,jsx,tsx}",
  ],
  theme: {
    extend: {
      // Палитра панели: тёмная земля, одна акцентная и три статусных
      colors: {
        ground: '#0B1018',
        side: '#101722',
        surf: '#141D2A',
        surf2: '#1C2839',
        line: '#2A394D',
        fg: '#EDF3FC',
        mute: '#B1C0D4',
        dim: '#90A2BA',
        acc: { DEFAULT: '#78B7FF', bg: '#1C3452', hover: '#A5D1FF' },
        ok: { DEFAULT: '#4CC38A', bg: '#15301F' },
        warn: { DEFAULT: '#F0B04A', bg: '#352A14' },
        err: { DEFAULT: '#F07A6E', bg: '#3A1D1B', soft: '#F4B3AC' },
      },
      fontFamily: {
        sans: ['"IBM Plex Sans"', 'system-ui', 'sans-serif'],
        mono: ['"IBM Plex Mono"', 'ui-monospace', 'monospace'],
      },
    },
  },
  plugins: [],
}
