package com.sippycupapp

import android.content.Context
import android.media.AudioAttributes
import android.media.AudioFocusRequest
import android.media.AudioManager
import android.media.MediaPlayer
import com.facebook.react.ReactPackage
import com.facebook.react.bridge.Arguments
import com.facebook.react.bridge.NativeModule
import com.facebook.react.bridge.Promise
import com.facebook.react.bridge.ReactApplicationContext
import com.facebook.react.bridge.ReactContextBaseJavaModule
import com.facebook.react.bridge.ReactMethod
import com.facebook.react.bridge.UiThreadUtil
import com.facebook.react.uimanager.ViewManager

/**
 * Plays one voicemail at a time (src/audio.ts). Everything runs on the main
 * thread, where MediaPlayer's callbacks arrive too.
 */
class AudioModule(private val ctx: ReactApplicationContext) : ReactContextBaseJavaModule(ctx) {
  private var player: MediaPlayer? = null
  private var ready = false
  private var ended = false
  private var starting: Promise? = null

  private val audio = ctx.getSystemService(Context.AUDIO_SERVICE) as AudioManager
  private val attributes = AudioAttributes.Builder()
      .setUsage(AudioAttributes.USAGE_MEDIA)
      .setContentType(AudioAttributes.CONTENT_TYPE_SPEECH)
      .build()
  // Other apps' music pauses while a message plays; theirs (or a call) pauses us.
  private val focus = AudioFocusRequest.Builder(AudioManager.AUDIOFOCUS_GAIN_TRANSIENT)
      .setAudioAttributes(attributes)
      .setOnAudioFocusChangeListener { change ->
        if (change < 0) UiThreadUtil.runOnUiThread { if (ready && player?.isPlaying == true) player?.pause() }
      }
      .build()

  override fun getName() = "SippyAudio"

  @ReactMethod
  fun start(url: String, promise: Promise) = UiThreadUtil.runOnUiThread {
    release()
    starting = promise
    try {
      val p = MediaPlayer()
      player = p
      p.setAudioAttributes(attributes)
      p.setOnPreparedListener {
        ready = true
        audio.requestAudioFocus(focus)
        it.start()
        starting?.resolve(null)
        starting = null
      }
      p.setOnCompletionListener {
        ended = true
        audio.abandonAudioFocusRequest(focus)
      }
      p.setOnErrorListener { _, what, extra ->
        val waiting = starting
        starting = null
        release()
        waiting?.reject("audio", "the recording wouldn't play ($what, $extra)")
        true
      }
      p.setDataSource(url)
      p.prepareAsync()
    } catch (e: Exception) {
      starting = null
      release()
      promise.reject("audio", e.message ?: "the recording wouldn't play", e)
    }
  }

  @ReactMethod
  fun pause() = UiThreadUtil.runOnUiThread {
    if (ready && player?.isPlaying == true) player?.pause()
    audio.abandonAudioFocusRequest(focus)
  }

  @ReactMethod
  fun resume() = UiThreadUtil.runOnUiThread {
    if (ready) {
      ended = false
      audio.requestAudioFocus(focus)
      player?.start()
    }
  }

  @ReactMethod
  fun seek(ms: Double) = UiThreadUtil.runOnUiThread {
    if (ready) {
      ended = false
      player?.seekTo(ms.toLong(), MediaPlayer.SEEK_CLOSEST)
    }
  }

  @ReactMethod
  fun stop() = UiThreadUtil.runOnUiThread { release() }

  /** {position, duration (ms), playing, ended}, or null with nothing loaded. */
  @ReactMethod
  fun status(promise: Promise) = UiThreadUtil.runOnUiThread {
    val p = player
    if (p == null || !ready) {
      promise.resolve(null)
    } else {
      val m = Arguments.createMap()
      m.putDouble("position", p.currentPosition.toDouble())
      m.putDouble("duration", p.duration.toDouble())
      m.putBoolean("playing", p.isPlaying)
      m.putBoolean("ended", ended)
      promise.resolve(m)
    }
  }

  private fun release() {
    starting?.reject("stopped", "stopped")
    starting = null
    if (player != null) audio.abandonAudioFocusRequest(focus)
    player?.release()
    player = null
    ready = false
    ended = false
  }

  override fun invalidate() {
    UiThreadUtil.runOnUiThread { release() }
    super.invalidate()
  }
}

class AudioPackage : ReactPackage {
  override fun createNativeModules(context: ReactApplicationContext): List<NativeModule> =
      listOf(AudioModule(context))

  override fun createViewManagers(context: ReactApplicationContext): List<ViewManager<*, *>> = emptyList()
}
