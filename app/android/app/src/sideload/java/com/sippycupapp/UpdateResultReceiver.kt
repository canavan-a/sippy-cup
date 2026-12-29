package com.sippycupapp

import android.content.BroadcastReceiver
import android.content.Context
import android.content.Intent
import android.content.pm.PackageInstaller
import android.util.Log
import androidx.core.content.IntentCompat

/**
 * What became of an install UpdateInstaller started. First Android asks for
 * the user's OK, on a screen the app has to open. Success isn't seen here:
 * the update replaces the running app.
 */
class UpdateResultReceiver : BroadcastReceiver() {
  override fun onReceive(context: Context, intent: Intent) {
    val c = context.applicationContext
    when (val status = intent.getIntExtra(PackageInstaller.EXTRA_STATUS, PackageInstaller.STATUS_FAILURE)) {
      PackageInstaller.STATUS_PENDING_USER_ACTION -> {
        val confirm = IntentCompat.getParcelableExtra(intent, Intent.EXTRA_INTENT, Intent::class.java) ?: return
        try {
          c.startActivity(confirm.addFlags(Intent.FLAG_ACTIVITY_NEW_TASK))
        } catch (e: Exception) {
          Log.w("UpdateInstaller", "couldn't open the confirmation", e)
          UpdateInstaller.openSystemInstaller(c)
        }
      }
      PackageInstaller.STATUS_SUCCESS -> {}
      // The user said no: the notification still offers it.
      PackageInstaller.STATUS_FAILURE_ABORTED -> {}
      else -> {
        // The phone's installer gets a go, and says why if it can't either.
        Log.w("UpdateInstaller", "install failed ($status): ${intent.getStringExtra(PackageInstaller.EXTRA_STATUS_MESSAGE)}")
        UpdateInstaller.openSystemInstaller(c)
      }
    }
  }
}
