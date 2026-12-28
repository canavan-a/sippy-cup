package com.sippycupapp

import android.annotation.SuppressLint
import android.app.Activity
import android.app.NotificationManager
import android.content.BroadcastReceiver
import android.content.Context
import android.content.Intent
import android.media.AudioDeviceInfo
import android.media.AudioFocusRequest
import android.media.AudioManager
import android.media.ToneGenerator
import android.net.ConnectivityManager
import android.net.Network
import android.net.NetworkCapabilities
import android.net.Uri
import android.net.wifi.WifiManager
import android.os.Build
import android.os.Handler
import android.os.Looper
import android.os.PowerManager
import android.provider.Settings
import com.facebook.react.ReactPackage
import com.facebook.react.bridge.Arguments
import com.facebook.react.bridge.NativeModule
import com.facebook.react.bridge.Promise
import com.facebook.react.bridge.ReactApplicationContext
import com.facebook.react.bridge.ReactContextBaseJavaModule
import com.facebook.react.bridge.ReactMethod
import com.facebook.react.modules.core.DeviceEventManagerModule
import com.facebook.react.uimanager.ViewManager
import okhttp3.ConnectionPool

/**
 * JS side of calls on Android (src/nativeCall.ts):
 * - the background listener (CallService): start it with the server and
 *   token, stop it on sign-out;
 * - what the user tapped on a call notification (answer, open), delivered
 *   as "SippyCallAction" events or from getLaunchAction() at startup;
 * - call audio: communication mode, speaker/earpiece, the proximity sensor
 *   blanking the screen at your ear, and audio focus;
 * - the settings a calling app needs (full-screen intents, battery).
 */
class CallModule(private val ctx: ReactApplicationContext) : ReactContextBaseJavaModule(ctx) {

  companion object {
    const val EXTRA_ACTION = "sippycup.action"
    /** The connections the app's own requests keep open (MainApplication). */
    val connections = ConnectionPool()
    private var instance: CallModule? = null
    private var pending: Pair<String, String?>? = null

    /** From MainActivity: an intent from a call notification. */
    fun deliver(intent: Intent?) {
      val action = intent?.getStringExtra(EXTRA_ACTION) ?: return
      val callId = intent.getStringExtra(CallService.EXTRA_CALL_ID)
      intent.removeExtra(EXTRA_ACTION)
      if (action == "answer") {
        // Stop the ringing now; JS takes it from here.
        CallService.ringingCallId = null
      }
      val m = instance
      if (m != null && m.ctx.hasActiveReactInstance()) {
        m.emit(action, callId)
      } else {
        pending = action to callId
      }
    }

    fun dismissRinging() {
      instance?.emit("dismiss", null)
    }
  }

  private val audio = ctx.getSystemService(AudioManager::class.java)
  private var focus: AudioFocusRequest? = null
  private var proximity: PowerManager.WakeLock? = null
  private var speaker = false
  private var wifi: WifiManager.WifiLock? = null

  init {
    instance = this
  }

  override fun getName() = "SippyCall"

  private fun emit(action: String, callId: String?) {
    val m = Arguments.createMap()
    m.putString("action", action)
    m.putString("callId", callId)
    ctx.getJSModule(DeviceEventManagerModule.RCTDeviceEventEmitter::class.java).emit("SippyCallAction", m)
  }

  @ReactMethod fun addListener(@Suppress("UNUSED_PARAMETER") name: String) {}

  @ReactMethod fun removeListeners(@Suppress("UNUSED_PARAMETER") count: Int) {}

  /** The notification action that opened the app, once. */
  @ReactMethod
  fun getLaunchAction(promise: Promise) {
    val p = pending
    pending = null
    if (p == null) {
      promise.resolve(null)
      return
    }
    val m = Arguments.createMap()
    m.putString("action", p.first)
    m.putString("callId", p.second)
    promise.resolve(m)
  }

  /** Start listening for calls in the background (or stop: nulls). */
  @ReactMethod
  fun configure(server: String?, token: String?) {
    CallService.configure(ctx, server, token)
  }

  /**
   * The server and token the call service was last given, or null. The app
   * falls back to these when the Keystore copy of its sign-in can't be read
   * (it has been lost across app updates), so an update doesn't sign it out.
   */
  @ReactMethod
  fun savedSession(promise: Promise) {
    val p = CallService.prefs(ctx)
    val server = p.getString("server", null)
    val token = p.getString("token", null)
    if (server.isNullOrEmpty() || token.isNullOrEmpty()) {
      promise.resolve(null)
      return
    }
    val m = Arguments.createMap()
    m.putString("server", server)
    m.putString("token", token)
    promise.resolve(m)
  }

  @ReactMethod
  fun callStarted(peer: String) {
    CallService.start(ctx, CallService.ACTION_CALL_STARTED, peer)
    ctx.getSystemService(NotificationManager::class.java).cancel(CallService.ID_RING)
    audio.mode = AudioManager.MODE_IN_COMMUNICATION
    val req =
        AudioFocusRequest.Builder(AudioManager.AUDIOFOCUS_GAIN_TRANSIENT)
            .setAudioAttributes(
                android.media.AudioAttributes.Builder()
                    .setUsage(android.media.AudioAttributes.USAGE_VOICE_COMMUNICATION)
                    .setContentType(android.media.AudioAttributes.CONTENT_TYPE_SPEECH)
                    .build())
            .build()
    audio.requestAudioFocus(req)
    focus = req
    setSpeaker(false)
    wifiAwake(true)
    watchNetwork(true)
  }

  // The network the phone uses, during a call: when it changes, the call
  // needs a new path to the server ("SippyCallNetwork" events).
  private var network: ConnectivityManager.NetworkCallback? = null

  private fun watchNetwork(on: Boolean) {
    val cm = ctx.getSystemService(ConnectivityManager::class.java)
    network?.let { cm.unregisterNetworkCallback(it) }
    network = null
    if (!on) return
    val cb =
        object : ConnectivityManager.NetworkCallback() {
          private var now: Network? = null
          private var first = true

          // Right after onAvailable, and again whenever anything about the
          // network changes: only a different network counts.
          override fun onCapabilitiesChanged(n: Network, caps: NetworkCapabilities) {
            if (n == now) return
            now = n
            tell(
                when {
                  caps.hasTransport(NetworkCapabilities.TRANSPORT_WIFI) -> "wifi"
                  caps.hasTransport(NetworkCapabilities.TRANSPORT_CELLULAR) -> "cell"
                  else -> "other"
                },
                first)
            first = false
          }

          override fun onLost(n: Network) {
            now = null
            tell("none", false)
          }
        }
    network = cb
    cm.registerDefaultNetworkCallback(cb)
  }

  private fun tell(kind: String, first: Boolean) {
    if (!ctx.hasActiveReactInstance()) return
    val m = Arguments.createMap()
    m.putString("kind", kind)
    m.putBoolean("moved", !first)
    ctx.getJSModule(DeviceEventManagerModule.RCTDeviceEventEmitter::class.java).emit("SippyCallNetwork", m)
  }

  /** Drop idle connections to the server: after a network change they're dead. */
  @ReactMethod
  fun freshConnections() {
    connections.evictAll()
  }

  /**
   * Keep Wi-Fi out of power save during a call: dozing between beacons, it
   * holds packets back and delivers them in bursts.
   */
  private fun wifiAwake(on: Boolean) {
    wifi?.let { if (it.isHeld) it.release() }
    wifi = null
    if (!on) return
    // Before Android 14 the low-latency mode stops with the screen (at your
    // ear), so use the older one, which doesn't; 14 merged them.
    @Suppress("DEPRECATION")
    val mode =
        if (Build.VERSION.SDK_INT >= 34) WifiManager.WIFI_MODE_FULL_LOW_LATENCY
        else WifiManager.WIFI_MODE_FULL_HIGH_PERF
    wifi =
        ctx.applicationContext.getSystemService(WifiManager::class.java).createWifiLock(mode, "sippycup:call").apply {
          setReferenceCounted(false)
          acquire()
        }
  }

  @ReactMethod
  fun callEnded() {
    ctx.currentActivity?.let { a -> a.runOnUiThread { (a as? MainActivity)?.callUiDone() } }
    CallService.start(ctx, CallService.ACTION_CALL_ENDED)
    proximityOff()
    wifiAwake(false)
    watchNetwork(false)
    if (Build.VERSION.SDK_INT >= 31) audio.clearCommunicationDevice()
    @Suppress("DEPRECATION")
    audio.isSpeakerphoneOn = false
    focus?.let { audio.abandonAudioFocusRequest(it) }
    focus = null
    audio.mode = AudioManager.MODE_NORMAL
  }

  // The keypad's soft beeps (DTMF tones at a low volume).
  private var tones: ToneGenerator? = null

  /** A short, quiet key tone for 0-9, * or #. */
  @ReactMethod
  fun keyTone(key: String) {
    val tone =
        when (key) {
          "*" -> ToneGenerator.TONE_DTMF_S
          "#" -> ToneGenerator.TONE_DTMF_P
          else -> key.toIntOrNull()?.takeIf { it in 0..9 }?.let { ToneGenerator.TONE_DTMF_0 + it } ?: return
        }
    try {
      val g = tones ?: ToneGenerator(AudioManager.STREAM_DTMF, 35).also { tones = it }
      g.startTone(tone, 90)
    } catch (_: RuntimeException) {
      // no audio right now (another app holds it); a missing beep is fine
    }
  }

  /**
   * Speaker or earpiece. A headset (wired or Bluetooth) wins over the
   * earpiece when there is one.
   */
  /** The app's Ignore: stop this phone ringing, leave the call ringing elsewhere. */
  @ReactMethod
  fun ignoreRinging(callId: String) {
    CallService.ignore(ctx, callId)
  }

  @ReactMethod
  fun setSpeaker(on: Boolean) {
    speaker = on
    if (Build.VERSION.SDK_INT >= 31) {
      val devices = audio.availableCommunicationDevices
      val pick =
          if (on) devices.firstOrNull { it.type == AudioDeviceInfo.TYPE_BUILTIN_SPEAKER }
          else
              devices.firstOrNull {
                it.type == AudioDeviceInfo.TYPE_BLUETOOTH_SCO ||
                    it.type == AudioDeviceInfo.TYPE_BLE_HEADSET ||
                    it.type == AudioDeviceInfo.TYPE_WIRED_HEADSET ||
                    it.type == AudioDeviceInfo.TYPE_USB_HEADSET
              } ?: devices.firstOrNull { it.type == AudioDeviceInfo.TYPE_BUILTIN_EARPIECE }
      if (pick != null) audio.setCommunicationDevice(pick)
    } else {
      @Suppress("DEPRECATION")
      audio.isSpeakerphoneOn = on
    }
    if (on) proximityOff() else proximityOn()
  }

  @SuppressLint("WakelockTimeout")
  private fun proximityOn() {
    if (proximity?.isHeld == true) return
    val pm = ctx.getSystemService(PowerManager::class.java)
    if (!pm.isWakeLockLevelSupported(PowerManager.PROXIMITY_SCREEN_OFF_WAKE_LOCK)) return
    proximity = pm.newWakeLock(PowerManager.PROXIMITY_SCREEN_OFF_WAKE_LOCK, "sippycup:proximity").apply { acquire() }
  }

  private fun proximityOff() {
    proximity?.let { if (it.isHeld) it.release() }
    proximity = null
  }

  /** What a calling app needs, for the Settings screen. */
  @ReactMethod
  fun permissionsState(promise: Promise) {
    val m = Arguments.createMap()
    val nm = ctx.getSystemService(NotificationManager::class.java)
    m.putBoolean("fullScreen", if (Build.VERSION.SDK_INT >= 34) nm.canUseFullScreenIntent() else true)
    m.putBoolean("notifications", nm.areNotificationsEnabled())
    m.putBoolean(
        "battery", ctx.getSystemService(PowerManager::class.java).isIgnoringBatteryOptimizations(ctx.packageName))
    promise.resolve(m)
  }

  @ReactMethod
  fun openFullScreenSettings() {
    if (Build.VERSION.SDK_INT >= 34) {
      start(Intent(Settings.ACTION_MANAGE_APP_USE_FULL_SCREEN_INTENT, Uri.parse("package:${ctx.packageName}")))
    }
  }

  @SuppressLint("BatteryLife")
  @ReactMethod
  fun openBatterySettings() {
    start(Intent(Settings.ACTION_REQUEST_IGNORE_BATTERY_OPTIMIZATIONS, Uri.parse("package:${ctx.packageName}")))
  }

  @ReactMethod
  fun openNotificationSettings() {
    start(Intent(Settings.ACTION_APP_NOTIFICATION_SETTINGS).putExtra(Settings.EXTRA_APP_PACKAGE, ctx.packageName))
  }

  private fun start(i: Intent) {
    val a: Activity? = ctx.currentActivity
    if (a != null) a.startActivity(i) else ctx.startActivity(i.addFlags(Intent.FLAG_ACTIVITY_NEW_TASK))
  }

  // The "waiting for audio" beeps: a soft double beep every 2s in the call's
  // own audio (earpiece, speaker or headset) while the call's connection is
  // down, so silence doesn't sound like the other person went quiet.
  private val waitHandler = Handler(Looper.getMainLooper())
  private var waitTones: ToneGenerator? = null
  private val waitBeep =
      object : Runnable {
        override fun run() {
          try {
            val g = waitTones ?: ToneGenerator(AudioManager.STREAM_VOICE_CALL, 45).also { waitTones = it }
            g.startTone(ToneGenerator.TONE_PROP_BEEP2, 300)
          } catch (_: RuntimeException) {
            // no audio right now; the screen still says what's happening
          }
          waitHandler.postDelayed(this, 2000)
        }
      }

  @ReactMethod
  fun waitingTone(on: Boolean) {
    waitHandler.removeCallbacks(waitBeep)
    if (on) {
      waitHandler.post(waitBeep)
    } else {
      waitTones?.release()
      waitTones = null
    }
  }

  override fun invalidate() {
    waitingTone(false)
    wifiAwake(false)
    watchNetwork(false)
    if (instance == this) instance = null
    super.invalidate()
  }
}

/** Decline on the ringing notification, without opening the app. */
class CallActionReceiver : BroadcastReceiver() {
  companion object {
    const val DECLINE = "com.sippycupapp.DECLINE"
    const val IGNORE = "com.sippycupapp.IGNORE"
  }

  override fun onReceive(context: Context, intent: Intent) {
    val id = intent.getStringExtra(CallService.EXTRA_CALL_ID) ?: return
    if (intent.action == IGNORE) {
      CallService.ignore(context, id)
      CallModule.dismissRinging()
      return
    }
    if (intent.action != DECLINE) return
    CallService.ringingCallId = null
    context.getSystemService(NotificationManager::class.java).cancel(CallService.ID_RING)
    CallService.hangup(context, id)
    CallModule.dismissRinging()
  }
}

/** Listen again after a reboot or an update. */
class BootReceiver : BroadcastReceiver() {
  override fun onReceive(context: Context, intent: Intent) {
    if (CallService.configured(context)) CallService.start(context)
  }
}

class CallPackage : ReactPackage {
  override fun createNativeModules(context: ReactApplicationContext): List<NativeModule> =
      listOf(CallModule(context))

  override fun createViewManagers(context: ReactApplicationContext): List<ViewManager<*, *>> = emptyList()
}
