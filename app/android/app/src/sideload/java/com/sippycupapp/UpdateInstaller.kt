package com.sippycupapp

import android.Manifest
import android.app.DownloadManager
import android.app.NotificationChannel
import android.app.NotificationManager
import android.app.PendingIntent
import android.content.Context
import android.content.Intent
import android.content.pm.PackageInstaller
import android.net.Uri
import android.os.Build
import android.os.Environment
import android.util.Log
import androidx.annotation.RequiresApi
import androidx.core.app.NotificationCompat
import androidx.core.content.FileProvider
import java.io.File
import kotlin.concurrent.thread

/**
 * The background half of an app update. A download the user started is
 * remembered here (so it survives the app being closed); when it finishes
 * (UpdateDownloadReceiver) the installer opens at once if sippy-cup is on
 * screen, and otherwise a "ready to install" notification offers it (Android
 * won't let a backgrounded app open the installer itself) and it opens on its
 * own the next time the app comes back (MainActivity.onResume).
 */
object UpdateInstaller {
  private const val PREFS = "sippycup.update"
  private const val CHANNEL = "sippycup-updates"
  private const val NOTIFY_ID = 0x5c_0d
  private const val TAG = "UpdateInstaller"

  /** MainActivity, opened from the "ready to install" notification. */
  const val EXTRA_INSTALL = "sippycup.installUpdate"

  /** Set by MainActivity: whether the app is on screen right now. */
  @Volatile var foreground = false

  private fun prefs(c: Context) = c.getSharedPreferences(PREFS, Context.MODE_PRIVATE)

  fun apkFile(c: Context, version: String) =
      File(c.getExternalFilesDir(Environment.DIRECTORY_DOWNLOADS), "sippycup-$version.apk")

  /** Starts the download in the background; returns at once. */
  fun start(c: Context, url: String, version: String): Long {
    val dm = c.getSystemService(Context.DOWNLOAD_SERVICE) as DownloadManager
    prefs(c).getLong("id", -1).takeIf { it >= 0 }?.let { dm.remove(it) } // replace an older one
    val file = apkFile(c, version)
    file.delete() // never let the installer see a half-written file
    val req =
        DownloadManager.Request(Uri.parse(url))
            .setTitle("sippy-cup $version")
            .setDescription("Downloading update")
            .setMimeType("application/vnd.android.package-archive")
            // The system's own notification, with a progress bar, while it runs.
            .setNotificationVisibility(DownloadManager.Request.VISIBILITY_VISIBLE)
            .setDestinationInExternalFilesDir(c, Environment.DIRECTORY_DOWNLOADS, file.name)
    val id = dm.enqueue(req)
    prefs(c).edit().putLong("id", id).putString("version", version).putBoolean("ready", false).putBoolean("prompted", false).apply()
    return id
  }

  /** The download with this id finished (or failed). */
  fun onDownloadComplete(c: Context, id: Long) {
    val p = prefs(c)
    if (p.getLong("id", -1) != id) return
    val version = p.getString("version", null) ?: return
    val dm = c.getSystemService(Context.DOWNLOAD_SERVICE) as DownloadManager
    val ok =
        dm.query(DownloadManager.Query().setFilterById(id))?.use { cur ->
          cur.moveToFirst() &&
              cur.getInt(cur.getColumnIndexOrThrow(DownloadManager.COLUMN_STATUS)) == DownloadManager.STATUS_SUCCESSFUL
        } ?: false
    if (!ok || !apkFile(c, version).exists()) {
      p.edit().clear().apply()
      return
    }
    p.edit().putBoolean("ready", true).apply()
    notifyReady(c, version)
    if (foreground) prompt(c)
  }

  /**
   * On returning to the app: open the installer once for a finished download,
   * or again if [asked] (the notification was tapped).
   */
  fun promptIfPending(c: Context, asked: Boolean = false) {
    val p = prefs(c)
    if (!p.getBoolean("ready", false) || (p.getBoolean("prompted", false) && !asked)) return
    val version = p.getString("version", null) ?: return
    if (!apkFile(c, version).exists() || !newerThanInstalled(c, version)) {
      p.edit().clear().apply()
      cancelNotice(c)
      return
    }
    prompt(c)
  }

  private fun prompt(c: Context) {
    val app = c.applicationContext
    val version = prefs(app).getString("version", null) ?: return
    if (Build.VERSION.SDK_INT < 34) {
      openSystemInstaller(app)
      return
    }
    prefs(app).edit().putBoolean("prompted", true).apply()
    thread(name = "sippycup-update") {
      try {
        installKeepingPermissions(app, apkFile(app, version))
      } catch (e: Exception) {
        Log.w(TAG, "own install failed, using the system installer", e)
        openSystemInstaller(app)
      }
    }
  }

  /** Hand the APK to the phone's installer. */
  fun openSystemInstaller(c: Context) {
    val version = prefs(c).getString("version", null) ?: return
    try {
      c.startActivity(installIntent(c, version).addFlags(Intent.FLAG_ACTIVITY_NEW_TASK))
      prefs(c).edit().putBoolean("prompted", true).apply()
    } catch (_: Exception) {
      // The notification still offers it.
    }
  }

  /**
   * Install from the app itself, so the update can say that full-screen calls
   * stay on: installed by the phone's installer, they came back off after
   * each update. It's the one special permission Android 14+ lets any
   * installer set. If it's off now, it's left alone. Android still asks the
   * user to confirm (UpdateResultReceiver opens that).
   */
  @RequiresApi(34)
  private fun installKeepingPermissions(c: Context, apk: File) {
    val installer = c.packageManager.packageInstaller
    // Left over from an update that was never confirmed.
    installer.mySessions.forEach { runCatching { installer.abandonSession(it.sessionId) } }
    val params =
        PackageInstaller.SessionParams(PackageInstaller.SessionParams.MODE_FULL_INSTALL).apply {
          setAppPackageName(c.packageName)
          setSize(apk.length())
          if (c.getSystemService(NotificationManager::class.java).canUseFullScreenIntent()) {
            setPermissionState(
                Manifest.permission.USE_FULL_SCREEN_INTENT, PackageInstaller.SessionParams.PERMISSION_STATE_GRANTED)
          }
        }
    val id = installer.createSession(params)
    try {
      installer.openSession(id).use { session ->
        session.openWrite("sippycup.apk", 0, apk.length()).use { out ->
          apk.inputStream().use { it.copyTo(out, 1 shl 16) }
          session.fsync(out)
        }
        // Mutable: the system adds the result to it.
        val result =
            PendingIntent.getBroadcast(
                c,
                NOTIFY_ID,
                Intent(c, UpdateResultReceiver::class.java),
                PendingIntent.FLAG_UPDATE_CURRENT or PendingIntent.FLAG_MUTABLE)
        session.commit(result.intentSender)
      }
    } catch (e: Exception) {
      runCatching { installer.abandonSession(id) }
      throw e
    }
  }

  private fun installIntent(c: Context, version: String): Intent {
    val uri = FileProvider.getUriForFile(c, c.packageName + ".updateprovider", apkFile(c, version))
    return Intent(Intent.ACTION_VIEW)
        .setDataAndType(uri, "application/vnd.android.package-archive")
        .addFlags(Intent.FLAG_GRANT_READ_URI_PERMISSION)
  }

  private fun notifyReady(c: Context, version: String) {
    val nm = c.getSystemService(Context.NOTIFICATION_SERVICE) as NotificationManager
    if (Build.VERSION.SDK_INT >= Build.VERSION_CODES.O && nm.getNotificationChannel(CHANNEL) == null) {
      nm.createNotificationChannel(NotificationChannel(CHANNEL, "App updates", NotificationManager.IMPORTANCE_HIGH))
    }
    val tap =
        PendingIntent.getActivity(
            c,
            NOTIFY_ID,
            Intent(c, MainActivity::class.java)
                .putExtra(EXTRA_INSTALL, true)
                .addFlags(Intent.FLAG_ACTIVITY_NEW_TASK or Intent.FLAG_ACTIVITY_SINGLE_TOP),
            PendingIntent.FLAG_UPDATE_CURRENT or PendingIntent.FLAG_IMMUTABLE)
    val n =
        NotificationCompat.Builder(c, CHANNEL)
            .setSmallIcon(R.drawable.ic_notification)
            .setContentTitle("sippy-cup $version is ready")
            .setContentText("Tap to install the update.")
            .setPriority(NotificationCompat.PRIORITY_HIGH)
            .setContentIntent(tap)
            .setAutoCancel(true)
            .build()
    try {
      nm.notify(NOTIFY_ID, n)
    } catch (_: SecurityException) {
      // Notifications are off; it'll still open when the app comes back.
    }
  }

  private fun cancelNotice(c: Context) {
    (c.getSystemService(Context.NOTIFICATION_SERVICE) as NotificationManager).cancel(NOTIFY_ID)
  }

  private fun newerThanInstalled(c: Context, version: String): Boolean {
    val installed = c.packageManager.getPackageInfo(c.packageName, 0).versionName ?: return true
    val a = version.split('.', '-').map { it.toIntOrNull() ?: 0 }
    val b = installed.split('.', '-').map { it.toIntOrNull() ?: 0 }
    for (i in 0 until maxOf(a.size, b.size)) {
      val d = a.getOrElse(i) { 0 } - b.getOrElse(i) { 0 }
      if (d != 0) return d > 0
    }
    return false
  }
}
