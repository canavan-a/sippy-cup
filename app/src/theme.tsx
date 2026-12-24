// The one look: "Grape juice", a deep purple dark theme (picked from the
// options on art/preview). Layout stays in each screen's StyleSheet; only
// colors come from here. Not a setting: every app looks the same.
import React from 'react';

export type ThemeName = 'grape';

export interface Theme {
  name: ThemeName;
  bg: string;
  surface: string;
  surfaceAlt: string;
  border: string;
  text: string;
  textMuted: string;
  primary: string;
  primaryText: string;
  danger: string;
  dangerBg: string;
  warning: string;
  warningBg: string;
  success: string;
  bubbleUser: string;
  bubbleUserText: string;
  bubbleAssistant: string;
  bubbleAssistantText: string;
  codeBg: string;
  codeBorder: string;
  codeText: string;
  inlineCodeBg: string;
}

const grape: Theme = {
  name: 'grape',
  bg: '#140f1f',
  surface: '#1c1530',
  surfaceAlt: '#271d40',
  border: '#352a52',
  text: '#ece4ff',
  textMuted: '#9a8cc0',
  primary: '#a970ff',
  primaryText: '#140f1f',
  danger: '#ff6b8b',
  dangerBg: '#3a1426',
  warning: '#e5b84f',
  warningBg: '#33280f',
  success: '#5fd39a',
  bubbleUser: '#a970ff',
  bubbleUserText: '#140f1f',
  bubbleAssistant: '#271d40',
  bubbleAssistantText: '#ece4ff',
  codeBg: '#1c1530',
  codeBorder: '#352a52',
  codeText: '#ddd2ff',
  inlineCodeBg: '#2c2147',
};

export const theme = grape;

/** Kept so screens and the root don't care that there's only one theme. */
export function ThemeProvider({children}: {children: React.ReactNode}): React.JSX.Element {
  return <>{children}</>;
}

export function useTheme(): Theme {
  return grape;
}
