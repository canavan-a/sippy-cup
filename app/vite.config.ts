import path from 'path';

import {defineConfig} from 'vite';
import react from '@vitejs/plugin-react';

// Aliases "react-native" -> "react-native-web" so the same src/App.tsx that
// Metro builds for Android renders in a browser, with Vite's HMR. The server
// URL is a runtime setting (src/settings.ts), so nothing is injected here.
// The react-native-svg handling is super-chat's (see its vite.config.ts for
// the long story): lucide icons draw through it.
export default defineConfig(({mode}) => ({
  plugins: [react({include: /\.(jsx|js|tsx|ts)$/})],
  resolve: {
    alias: {
      // Specific "react-native/..." aliases first: Vite matches in order.
      // react-native-svg's own web shapes, not its native (Fabric) entry.
      'react-native-svg': path.resolve(__dirname, 'node_modules/react-native-svg/lib/module/elements.web.js'),
      'react-native/Libraries/Utilities/codegenNativeComponent': path.resolve(__dirname, 'src/stubs/codegenNativeComponentWebStub.ts'),
      // react-native-web plus the TurboModuleRegistry react-native-svg asks for.
      'react-native': path.resolve(__dirname, 'src/stubs/reactNativeWebShim.ts'),
      '@react-native/assets-registry/registry': path.resolve(__dirname, 'src/stubs/assetsRegistryWebStub.ts'),
    },
    // .web.ts first, so keystore.web.ts replaces keystore.ts.
    extensions: ['.web.tsx', '.web.ts', '.web.jsx', '.web.js', '.tsx', '.ts', '.jsx', '.js'],
  },
  // The dev pre-bundler (esbuild) needs the same .web.* preference, or it
  // pulls in native-only files such as safe-area-context's codegen specs.
  optimizeDeps: {
    esbuildOptions: {
      resolveExtensions: ['.web.tsx', '.web.ts', '.web.jsx', '.web.js', '.tsx', '.ts', '.jsx', '.js', '.mjs', '.json'],
    },
  },
  define: {
    'process.env.NODE_ENV': JSON.stringify(mode === 'production' ? 'production' : 'development'),
    // React Native's `global`, which react-native-web's Animated still uses.
    global: 'globalThis',
  },
  server: {
    // The dev server proxies the API to run-sippycup, so the web app can use
    // its own origin as the server URL.
    proxy: {
      '/v1': {target: 'http://127.0.0.1:8090', ws: true},
      '/health': 'http://127.0.0.1:8090',
    },
  },
}));
