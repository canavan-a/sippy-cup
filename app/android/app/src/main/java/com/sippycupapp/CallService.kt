package com.sippycupapp

import android.Manifest
import android.app.Notification
import android.app.NotificationChannel
import android.app.NotificationManager
import android.app.PendingIntent
import android.app.Person
import android.app.Service
import android.content.Context
import android.content.Intent
import android.content.pm.PackageManager
import android.content.pm.ServiceInfo
import android.media.AudioAttributes
import android.media.RingtoneManager
import android.net.ConnectivityManager
import android.net.Network
import android.os.Build
import android.os.Handler
import android.os.IBinder
import android.os.Looper
import android.os.PowerManager
import android.util.Log
import java.util.concurrent.TimeUnit
import okhttp3.MediaType.Companion.toMediaType
import okhttp3.OkHttpClient
import okhttp3.Request
import okhttp3.RequestBody.Companion.toRequestBody
import okhttp3.Response
import okhttp3.WebSocket
import okhttp3.WebSocketListener
import org.json.JSONObject

/**
 * Keeps the phone reachable for calls while the app is in the background or
 * closed: a foreground service holding its own WebSocket to the server (the
 * same /v1/ws the app uses). When a call rings it posts a full-screen,
 * ringing CallStyle notification, which shows over the lock screen like the
 * phone app's. During a call it runs as a phoneCall/microphone service so
 * the audio keeps going with the screen off.
 *
 * There's no Firebase push (sideloaded, no Google account needed): this
 * socket is the push channel, which is why the app asks to be left out of
 * battery optimization.
 */
class CallService : Service() {

  companion object {
    private const val TAG = "SippyCall"
    const val CHANNEL_LINE = "line"
    const val CHANNEL_RING = "ring"
    const val CHANNEL_CALL = "call"
    const val ID_LINE = 1
    const val ID_RING = 2

    const val ACTION_START = "com.sippycupapp.START"
    const val ACTION_CALL_STARTED = "com.sippycupapp.CALL_STARTED"
    const val ACTION_CALL_ENDED = "com.sippycupapp.CALL_ENDED"
    const val ACTION_IGNORE = "com.sippycupapp.IGNORE"

    const val EXTRA_PEER = "peer"
    const val EXTRA_CALL_ID = "callId"

    private const val PREFS = "sippycup.calls"

    fun prefs(ctx: Context) = ctx.getSharedPreferences(PREFS, Context.MODE_PRIVATE)

    /** Saves where to listen and starts (or restarts) the service. */
    fun configure(ctx: Context, server: String?, token: String?) {
      prefs(ctx).edit().putString("server", server).putString("token", token).apply()
      if (server.isNullOrEmpty() || token.isNullOrEmpty()) {
        ctx.stopService(Intent(ctx, CallService::class.java))
      } else {
        start(ctx)
      }
    }

    fun configured(ctx: Context): Boolean =
        !prefs(ctx).getString("server", null).isNullOrEmpty() && !prefs(ctx).getString("token", null).isNullOrEmpty()

    fun start(ctx: Context, action: String = ACTION_START, peer: String? = null) {
      val i = Intent(ctx, CallService::class.java).setAction(action)
      if (peer != null) i.putExtra(EXTRA_PEER, peer)
      try {
        ctx.startForegroundService(i)
      } catch (e: Exception) {
        // Android 12+ refuses to start one from the background in some
        // states; the app starts it again when it's opened.
        Log.w(TAG, "couldn't start the call service", e)
      }
    }

    // Calls let ring through on this phone (Ignore): never ring for them again.
    val ignored: MutableSet<String> = java.util.Collections.synchronizedSet(HashSet())

    /** Stop ringing for a call here only; other devices keep ringing. */
    fun ignore(ctx: Context, callId: String) {
      ignored.add(callId)
      val i = Intent(ctx, CallService::class.java).setAction(ACTION_IGNORE).putExtra(EXTRA_CALL_ID, callId)
      try {
        ctx.startForegroundService(i)
      } catch (e: Exception) {
        Log.w(TAG, "couldn't reach the call service", e)
      }
    }

    /** POST /v1/calls/:id/hangup from native code (Decline on the notification). */
    fun hangup(ctx: Context, callId: String) {
      val server = prefs(ctx).getString("server", null) ?: return
      val token = prefs(ctx).getString("token", null) ?: return
      val req = Request.Builder()
          .url("$server/v1/calls/$callId/hangup")
          .header("Authorization", "Bearer $token")
          .post("{}".toRequestBody("application/json".toMediaType()))
          .build()
      Thread {
        try {
          http.newCall(req).execute().close()
        } catch (e: Exception) {
          Log.w(TAG, "hangup failed", e)
        }
      }.start()
    }

    private val http = OkHttpClient.Builder().readTimeout(0, TimeUnit.MILLISECONDS).build()

    /** The call ringing now (shown by the notification), if any. */
    @Volatile var ringingCallId: String? = null
    @Volatile var ringingPeer: String? = null
  }

  private val main = Handler(Looper.getMainLooper())
  private var ws: WebSocket? = null
  private var stopped = false
  private var backoff = 1000L
  private var inCall: String? = null
  private var wakeLock: PowerManager.WakeLock? = null
  private val netCallback =
      object : ConnectivityManager.NetworkCallback() {
        override fun onAvailable(network: Network) {
          // A new network: the old socket is probably dead; don't wait for
          // the ping to time out.
          main.post { reconnect(now = true) }
        }
      }

  override fun onBind(intent: Intent?): IBinder? = null

  override fun onCreate() {
    super.onCreate()
    channels()
    getSystemService(ConnectivityManager::class.java).registerDefaultNetworkCallback(netCallback)
  }

  override fun onStartCommand(intent: Intent?, flags: Int, startId: Int): Int {
    when (intent?.action) {
      ACTION_CALL_STARTED -> {
        inCall = intent.getStringExtra(EXTRA_PEER) ?: ""
        foreground()
      }
      ACTION_CALL_ENDED -> {
        inCall = null
        foreground()
      }
      ACTION_IGNORE -> {
        foreground()
        if (intent.getStringExtra(EXTRA_CALL_ID) == ringingCallId) stopRinging()
      }
      else -> foreground()
    }
    if (!configured(this)) {
      stopSelf()
      return START_NOT_STICKY
    }
    if (ws == null) connect()
    return START_STICKY
  }

  override fun onDestroy() {
    stopped = true
    ws?.close(1000, null)
    ws = null
    try {
      getSystemService(ConnectivityManager::class.java).unregisterNetworkCallback(netCallback)
    } catch (_: Exception) {}
    getSystemService(NotificationManager::class.java).cancel(ID_RING)
    releaseWake()
    super.onDestroy()
  }

  private fun channels() {
    val nm = getSystemService(NotificationManager::class.java)
    nm.createNotificationChannel(
        NotificationChannel(CHANNEL_LINE, "Ready for calls", NotificationManager.IMPORTANCE_MIN).apply {
          description = "Shown while sippy listens for calls in the background."
          setShowBadge(false)
        })
    nm.createNotificationChannel(
        NotificationChannel(CHANNEL_RING, "Incoming calls", NotificationManager.IMPORTANCE_HIGH).apply {
          description = "Rings for incoming calls."
          setSound(
              RingtoneManager.getDefaultUri(RingtoneManager.TYPE_RINGTONE),
              AudioAttributes.Builder()
                  .setUsage(AudioAttributes.USAGE_NOTIFICATION_RINGTONE)
                  .setContentType(AudioAttributes.CONTENT_TYPE_SONIFICATION)
                  .build())
          enableVibration(true)
          vibrationPattern = longArrayOf(0, 1000, 1000)
          lockscreenVisibility = Notification.VISIBILITY_PUBLIC
        })
    nm.createNotificationChannel(
        NotificationChannel(CHANNEL_CALL, "Ongoing call", NotificationManager.IMPORTANCE_LOW).apply {
          description = "Shown during a call."
          setShowBadge(false)
        })
  }

  private fun openApp(action: String?, callId: String?, code: Int): PendingIntent {
    val i =
        Intent(this, MainActivity::class.java)
            .addFlags(Intent.FLAG_ACTIVITY_NEW_TASK or Intent.FLAG_ACTIVITY_SINGLE_TOP)
    if (action != null) {
      i.putExtra(CallModule.EXTRA_ACTION, action).putExtra(EXTRA_CALL_ID, callId)
    }
    return PendingIntent.getActivity(
        this, code, i, PendingIntent.FLAG_UPDATE_CURRENT or PendingIntent.FLAG_IMMUTABLE)
  }

  /** The service's own notification: "ready" while idle, the call while in one. */
  private fun foreground() {
    val peer = inCall
    val n =
        if (peer != null) {
          Notification.Builder(this, CHANNEL_CALL)
              .setSmallIcon(R.drawable.ic_notification)
              .setContentTitle("On a call")
              .setContentText(Format.number(peer))
              .setOngoing(true)
              .setCategory(Notification.CATEGORY_CALL)
              .setUsesChronometer(true)
              .setContentIntent(openApp("show", null, 3))
              .build()
        } else {
          Notification.Builder(this, CHANNEL_LINE)
              .setSmallIcon(R.drawable.ic_notification)
              .setContentTitle("Ready for calls")
              .setContentText("sippy is listening for calls and texts")
              .setOngoing(true)
              .setContentIntent(openApp(null, null, 4))
              .build()
        }
    var type = 0
    if (peer != null) {
      type = ServiceInfo.FOREGROUND_SERVICE_TYPE_PHONE_CALL
      if (checkSelfPermission(Manifest.permission.RECORD_AUDIO) == PackageManager.PERMISSION_GRANTED) {
        type = type or ServiceInfo.FOREGROUND_SERVICE_TYPE_MICROPHONE
      }
    } else if (Build.VERSION.SDK_INT >= 34) {
      type = ServiceInfo.FOREGROUND_SERVICE_TYPE_SPECIAL_USE
    }
    try {
      if (Build.VERSION.SDK_INT >= 29) startForeground(ID_LINE, n, type) else startForeground(ID_LINE, n)
    } catch (e: Exception) {
      Log.w(TAG, "startForeground($type) refused; trying without call types", e)
      if (Build.VERSION.SDK_INT >= 34) {
        startForeground(ID_LINE, n, ServiceInfo.FOREGROUND_SERVICE_TYPE_SPECIAL_USE)
      }
    }
  }

  private fun connect() {
    if (stopped) return
    val server = prefs(this).getString("server", null) ?: return
    val token = prefs(this).getString("token", null) ?: return
    val url = server.replaceFirst(Regex("^http"), "ws") + "/v1/ws"
    ws =
        http.newWebSocket(
            Request.Builder().url(url).build(),
            object : WebSocketListener() {
              override fun onOpen(webSocket: WebSocket, response: Response) {
                webSocket.send(JSONObject().put("type", "auth").put("token", token).toString())
              }

              override fun onMessage(webSocket: WebSocket, text: String) {
                backoff = 1000
                val e =
                    try {
                      JSONObject(text)
                    } catch (_: Exception) {
                      return
                    }
                main.post { handle(e) }
              }

              override fun onClosed(webSocket: WebSocket, code: Int, reason: String) {
                main.post { closed(webSocket, code) }
              }

              override fun onFailure(webSocket: WebSocket, t: Throwable, response: Response?) {
                main.post { closed(webSocket, 0) }
              }
            })
  }

  private fun closed(socket: WebSocket, code: Int) {
    if (socket != ws) return
    ws = null
    if (code == 4001) {
      // Signed out (password changed, or signed out elsewhere).
      configure(this, null, null)
      return
    }
    reconnect(now = false)
  }

  private fun reconnect(now: Boolean) {
    if (stopped) return
    if (now) {
      ws?.cancel()
      ws = null
      backoff = 1000
    }
    if (ws != null) return
    main.removeCallbacksAndMessages(null)
    main.postDelayed({ if (ws == null) connect() }, if (now) 0 else backoff)
    backoff = (backoff * 2).coerceAtMost(30_000)
  }

  // Our numbers (DID → name, or the number when unnamed), from the status
  // event, so a ring can say which one was called.
  private var lineNames: Map<String, String> = emptyMap()

  // Names we gave numbers (the contacts event), so a ring shows "Mom".
  private var contactNames: Map<String, String> = emptyMap()

  private fun handle(e: JSONObject) {
    if (e.optString("type") == "contacts") {
      val list = e.optJSONArray("contacts") ?: return
      val names = HashMap<String, String>()
      for (i in 0 until list.length()) {
        val c = list.optJSONObject(i) ?: continue
        names[c.optString("number")] = c.optString("name")
      }
      contactNames = names
      return
    }
    if (e.optString("type") == "status") {
      val list = e.optJSONArray("lines") ?: return
      val names = LinkedHashMap<String, String>()
      for (i in 0 until list.length()) {
        val l = list.optJSONObject(i) ?: continue
        val id = l.optString("id")
        names[id] = l.optString("name").ifEmpty { Format.number(id) }
      }
      lineNames = names
      return
    }
    if (e.optString("type") != "call") return
    val call = e.optJSONObject("call") ?: return
    val id = call.optString("id")
    val status = call.optString("status")
    if (status == "ringing" && call.optString("direction") == "in") {
      // Already on a call here: this phone takes one at a time, so don't
      // ring over it (the app shows it; another device can answer).
      if (inCall == null && ringingCallId != id && id !in ignored) ring(id, call.optString("peer"), call.optString("line"))
    } else if (id == ringingCallId) {
      stopRinging()
    }
  }

  private fun ring(callId: String, peer: String, line: String) {
    ringingCallId = callId
    ringingPeer = peer
    val name = contactNames[peer]?.takeIf { it.isNotEmpty() } ?: Format.number(peer)
    val decline =
        PendingIntent.getBroadcast(
            this,
            5,
            Intent(this, CallActionReceiver::class.java)
                .setAction(CallActionReceiver.DECLINE)
                .putExtra(EXTRA_CALL_ID, callId),
            PendingIntent.FLAG_UPDATE_CURRENT or PendingIntent.FLAG_IMMUTABLE)
    val answer = openApp("answer", callId, 6)
    val ignore =
        PendingIntent.getBroadcast(
            this,
            8,
            Intent(this, CallActionReceiver::class.java)
                .setAction(CallActionReceiver.IGNORE)
                .putExtra(EXTRA_CALL_ID, callId),
            PendingIntent.FLAG_UPDATE_CURRENT or PendingIntent.FLAG_IMMUTABLE)
    val full = openApp("ring", callId, 7)
    val b =
        Notification.Builder(this, CHANNEL_RING)
            .setSmallIcon(R.drawable.ic_notification)
            .setContentTitle(name)
            .setContentText(
                lineNames[line]?.takeIf { lineNames.size > 1 }?.let { "Incoming call to $it" } ?: "Incoming call")
            .setCategory(Notification.CATEGORY_CALL)
            .setOngoing(true)
            .setAutoCancel(false)
            .setVisibility(Notification.VISIBILITY_PUBLIC)
            .setFullScreenIntent(full, true)
            .setContentIntent(full)
    if (Build.VERSION.SDK_INT >= 31) {
      val person = Person.Builder().setName(name).setImportant(true).build()
      b.setStyle(Notification.CallStyle.forIncomingCall(person, decline, answer))
      // Ignore: stop ringing here, let another device pick it up.
      b.addAction(Notification.Action.Builder(null, "Ignore", ignore).build())
    } else {
      b.addAction(Notification.Action.Builder(null, "Decline", decline).build())
      b.addAction(Notification.Action.Builder(null, "Ignore", ignore).build())
      b.addAction(Notification.Action.Builder(null, "Answer", answer).build())
    }
    val n = b.build()
    n.flags = n.flags or Notification.FLAG_INSISTENT // ring until answered
    getSystemService(NotificationManager::class.java).notify(ID_RING, n)
    // Light the screen up even if the full-screen intent is withheld.
    val pm = getSystemService(PowerManager::class.java)
    releaseWake()
    @Suppress("DEPRECATION")
    wakeLock =
        pm.newWakeLock(
                PowerManager.SCREEN_BRIGHT_WAKE_LOCK or PowerManager.ACQUIRE_CAUSES_WAKEUP,
                "sippycup:ring")
            .apply { acquire(45_000) }
  }

  private fun stopRinging() {
    ringingCallId = null
    ringingPeer = null
    getSystemService(NotificationManager::class.java).cancel(ID_RING)
    releaseWake()
    CallModule.dismissRinging()
  }

  private fun releaseWake() {
    wakeLock?.let { if (it.isHeld) it.release() }
    wakeLock = null
  }
}

/** Number formatting for notifications: +15185551234 → (518) 555-1234. */
object Format {
  fun number(e164: String): String {
    val d = e164.removePrefix("+")
    if (d.length == 11 && d.startsWith("1")) {
      return "(${d.substring(1, 4)}) ${d.substring(4, 7)}-${d.substring(7)}"
    }
    return if (e164 == "anonymous") "Unknown caller" else e164
  }
}
