/** @type {import('tailwindcss').Config} */
export default {
  darkMode: 'class',
  content: ['./index.html', './src/**/*.{js,ts,jsx,tsx}'],
  theme: {
    extend: {
      fontFamily: {
        sans: [
          '-apple-system',
          'BlinkMacSystemFont',
          '"SF Pro Display"',
          '"SF Pro Text"',
          'Inter',
          '"PingFang SC"',
          '"Hiragino Sans GB"',
          '"Microsoft YaHei"',
          'sans-serif',
        ],
        mono: [
          '"SF Mono"',
          '"JetBrains Mono"',
          '"Fira Code"',
          'ui-monospace',
          'SFMono-Regular',
          'Menlo',
          'Monaco',
          'Consolas',
          'monospace',
        ],
      },
      borderRadius: {
        '2.5xl': '1.25rem',
        '3xl': '1.5rem',
      },
      boxShadow: {
        glass:
          '0 12px 36px -12px rgba(31, 41, 82, 0.08), 0 2px 8px -2px rgba(31, 41, 82, 0.04), inset 0 1px 0 rgba(255, 255, 255, 0.88)',
        'glass-dark':
          '0 18px 42px -14px rgba(0, 0, 0, 0.55), 0 2px 10px -2px rgba(0, 0, 0, 0.35), inset 0 1px 0 rgba(255, 255, 255, 0.10)',
        dock:
          '0 18px 44px -10px rgba(31, 41, 82, 0.16), 0 4px 14px -2px rgba(31, 41, 82, 0.08), inset 0 1px 0 rgba(255, 255, 255, 0.95)',
        'dock-dark':
          '0 20px 48px -10px rgba(0, 0, 0, 0.72), 0 4px 16px -2px rgba(0, 0, 0, 0.45), inset 0 1px 0 rgba(255, 255, 255, 0.14)',
      },
    },
  },
  plugins: [],
};
