package com.sippycupapp

import android.app.KeyguardManager
import android.content.Intent
import android.os.Bundle
import com.facebook.react.ReactActivity
import com.facebook.react.ReactActivityDelegate
import com.facebook.react.defaults.DefaultNewArchitectureEntryPoint.fabricEnabled
import com.facebook.react.defaults.DefaultReactActivityDelegate

class MainActivity : ReactActivity() {

  override fun onCreate(savedInstanceState: Bundle?) {
    super.onCreate(null)
    forCall(intent)
  }

  override fun onNewIntent(intent: Intent) {
    super.onNewIntent(intent)
    setIntent(intent)
    forCall(intent)
  }

  /**
   * Opened from a call notification: show over the lock screen and wake it
   * (like the phone app), and tell JS what was tapped.
   */
  private fun forCall(intent: Intent?) {
    val action = intent?.getStringExtra(CallModule.EXTRA_ACTION) ?: return
    if (action == "ring" || action == "answer") {
      setShowWhenLocked(true)
      setTurnScreenOn(true)
      if (action == "answer") {
        getSystemService(KeyguardManager::class.java).requestDismissKeyguard(this, null)
      }
    }
    CallModule.deliver(intent)
  }

  /** Called from JS once no call is ringing or active: lock-screen rules again. */
  fun callUiDone() {
    setShowWhenLocked(false)
    setTurnScreenOn(false)
  }

  // Build-specific hooks (the sideload build's updater; see Flavor.kt).
  override fun onResume() {
    super.onResume()
    Flavor.onResume(this)
  }

  override fun onPause() {
    Flavor.onPause()
    super.onPause()
  }

  override fun getMainComponentName(): String = "SippycupApp"

  override fun createReactActivityDelegate(): ReactActivityDelegate =
      DefaultReactActivityDelegate(this, mainComponentName, fabricEnabled)
}
