import React, {useEffect, useState} from 'react';
import {BackHandler, Platform, StatusBar, StyleSheet, View} from 'react-native';
import {SafeAreaProvider, SafeAreaView} from 'react-native-safe-area-context';

import Intro from './components/Intro';
import {connectEvents, makeApi} from './api';
import {hasDialLink} from './dialLink';
import {loadToken, saveToken} from './keystore';
import {nativeCall} from './nativeCall';
import {phone} from './phone';
import HomeScreen, {HomeTab} from './screens/HomeScreen';
import InCallScreen from './screens/InCallScreen';
import LoginScreen from './screens/LoginScreen';
import CallBar, {OtherCalls} from './components/CallBar';
import {PixelField} from './components/PixelField';
import ContactScreen from './screens/ContactScreen';
import NewTextScreen from './screens/NewTextScreen';
import SettingsScreen from './screens/SettingsScreen';
import ThreadScreen from './screens/ThreadScreen';
import {settingsStore, useSettings} from './settings';
import {store, ThreadRef} from './store';
import {ThemeProvider, useTheme} from './theme';
import {updates} from './updates';

// One screen at a time, super-chat style: home, and what it opens. No
// bottom bar; the way back is the header's back arrow (or Android back).
type Route = {name: 'home'} | {name: 'thread'; thread: ThreadRef} | {name: 'new'} | {name: 'settings'}
  | {name: 'contact'; peer: string; line: string; back: Route};

export default function App(): React.JSX.Element {
  return (
    <SafeAreaProvider>
      <ThemeProvider>
        <Root />
      </ThemeProvider>
    </SafeAreaProvider>
  );
}

/**
 * The saved sign-in. The Keystore copy has been lost across app updates, so
 * when it's missing, the call service's copy (same server and token) is used
 * and written back, rather than asking for the server and password again.
 */
async function restoreSession(): Promise<string | null> {
  const [settings, tok] = await Promise.all([settingsStore.load(), loadToken()]);
  if (tok && settings.server) return tok;
  const saved = await nativeCall.savedSession();
  if (!saved || (settings.server && saved.server !== settings.server)) return tok;
  await saveToken(saved.token);
  if (!settings.server) await settingsStore.update({server: saved.server});
  return saved.token;
}

function Root(): React.JSX.Element {
  const t = useTheme();
  const settings = useSettings();
  const [token, setToken] = useState<string | null | undefined>(undefined);
  // The launch animation plays once, start to finish, even if loading is quicker.
  const [intro, setIntro] = useState(true);

  useEffect(() => {
    void restoreSession().then(setToken);
    // Sideloaded Android: look for a new APK now and on every return.
    updates.start();
  }, []);

  const signedIn = !!(settings.server && token);

  // While signed in: load everything and keep the event socket open.
  useEffect(() => {
    if (!settings.server || !token) return;
    const api = makeApi(settings.server, token);
    store.start(api);
    phone.start(api);
    // Android: the background service listens for calls with the same token.
    nativeCall.configure(settings.server, token);
    void nativeCall.askOnce();
    const stop = connectEvents(settings.server, token, store.apply, store.setConnected, () => signOut(false));
    // Opened from a call notification (Answer, or the ringing screen).
    void nativeCall.getLaunchAction().then(a => a && phone.onNativeAction(a));
    const unsub = nativeCall.onAction(phone.onNativeAction);
    return () => {
      unsub();
      stop();
      phone.stop();
      store.stop();
    };
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [settings.server, token]);

  const signIn = async (server: string, tok: string) => {
    await saveToken(tok);
    await settingsStore.update({server});
    setToken(tok);
  };

  const signOut = async (tellServer = true) => {
    if (tellServer && settings.server && token) {
      await makeApi(settings.server, token).logout().catch(() => {});
    }
    nativeCall.configure(null, null);
    await saveToken(null);
    setToken(null);
  };

  const barStyle = 'light-content'; // Grape juice is dark
  return (
    <SafeAreaView style={[styles.root, {backgroundColor: t.bg}]}>
      <StatusBar barStyle={barStyle} backgroundColor={t.bg} />
      {intro || token === undefined ? (
        <Intro onDone={() => setIntro(false)} />
      ) : signedIn ? (
        <Main onSignOut={() => signOut()} />
      ) : (
        <LoginScreen onSignedIn={signIn} />
      )}
    </SafeAreaView>
  );
}

function Main({onSignOut}: {onSignOut: () => void}): React.JSX.Element {
  const [route, setRoute] = useState<Route>({name: 'home'});
  const [tab, setTab] = useState<HomeTab>(() => (hasDialLink() ? 'dial' : 'texts'));
  const home = () => setRoute({name: 'home'});

  // Android back: to home, then out of the app.
  useEffect(() => {
    if (Platform.OS !== 'android') return;
    const sub = BackHandler.addEventListener('hardwareBackPress', () => {
      // A full-screen call shrinks to its bar first.
      const c = phone.get();
      if (c.phase !== 'idle' && c.phase !== 'ringing' && !c.minimized) {
        phone.minimize(true);
        return true;
      }
      if (route.name === 'home') return false;
      setRoute(route.name === 'contact' ? route.back : {name: 'home'});
      return true;
    });
    return () => sub.remove();
  }, [route]);

  const openThread = (thread: ThreadRef) => setRoute({name: 'thread', thread});
  // A person: from a recent call, or a conversation's header (back returns there).
  const openContact = (peer: string, line: string) => setRoute({name: 'contact', peer, line, back: route});

  return (
    <View style={styles.root}>
      {/* super-chat's pixel constellation, behind every screen. */}
      <PixelField />
      <CallBar />
      <OtherCalls />
      {route.name === 'home' ? (
        <HomeScreen
          tab={tab}
          onTab={setTab}
          onOpen={openThread}
          onContact={openContact}
          onNewText={() => setRoute({name: 'new'})}
          onSettings={() => setRoute({name: 'settings'})}
        />
      ) : route.name === 'thread' ? (
        <ThreadScreen
          key={route.thread.line + route.thread.peer}
          thread={route.thread}
          onBack={home}
          onContact={() => openContact(route.thread.peer, route.thread.line)}
        />
      ) : route.name === 'contact' ? (
        <ContactScreen key={route.peer} peer={route.peer} line={route.line} onBack={() => setRoute(route.back)} onText={openThread} />
      ) : route.name === 'new' ? (
        <NewTextScreen onBack={home} onOpen={openThread} />
      ) : (
        <SettingsScreen
          onBack={home}
          onSignOut={() => {
            void phone.hangup();
            onSignOut();
          }}
        />
      )}
      <InCallScreen />
    </View>
  );
}

const styles = StyleSheet.create({
  root: {flex: 1},
});
