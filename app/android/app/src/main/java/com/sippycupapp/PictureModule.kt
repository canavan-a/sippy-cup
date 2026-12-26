package com.sippycupapp

import android.content.ContentValues
import android.os.Build
import android.os.Environment
import android.provider.MediaStore
import com.facebook.react.ReactPackage
import com.facebook.react.bridge.NativeModule
import com.facebook.react.bridge.Promise
import com.facebook.react.bridge.ReactApplicationContext
import com.facebook.react.bridge.ReactContextBaseJavaModule
import com.facebook.react.bridge.ReactMethod
import com.facebook.react.uimanager.ViewManager
import java.io.IOException
import java.net.HttpURLConnection
import java.net.URL
import kotlin.concurrent.thread

/** Saves a picture from a text to the gallery, in Pictures/sippy (src/savePicture.ts). */
class PictureModule(private val ctx: ReactApplicationContext) : ReactContextBaseJavaModule(ctx) {
  override fun getName() = "SippyPicture"

  @ReactMethod
  fun save(url: String, name: String, type: String, promise: Promise) {
    // Before Android 10 this would need the storage permission.
    if (Build.VERSION.SDK_INT < Build.VERSION_CODES.Q) {
      promise.reject("unsupported", "it needs Android 10 or newer")
      return
    }
    thread(name = "save-picture") {
      val resolver = ctx.contentResolver
      val values = ContentValues().apply {
        put(MediaStore.Images.Media.DISPLAY_NAME, name)
        put(MediaStore.Images.Media.MIME_TYPE, type)
        put(MediaStore.Images.Media.RELATIVE_PATH, Environment.DIRECTORY_PICTURES + "/sippy")
        put(MediaStore.Images.Media.IS_PENDING, 1)
      }
      var conn: HttpURLConnection? = null
      try {
        conn = (URL(url).openConnection() as HttpURLConnection).apply {
          connectTimeout = 15_000
          readTimeout = 30_000
        }
        if (conn.responseCode != 200) throw IOException("the server answered ${conn.responseCode}")
        val uri = resolver.insert(MediaStore.Images.Media.EXTERNAL_CONTENT_URI, values)
            ?: throw IOException("the gallery refused it")
        try {
          val out = resolver.openOutputStream(uri) ?: throw IOException("the gallery refused it")
          out.use { o -> conn.inputStream.use { it.copyTo(o) } }
          resolver.update(uri, ContentValues().apply { put(MediaStore.Images.Media.IS_PENDING, 0) }, null, null)
        } catch (e: Exception) {
          resolver.delete(uri, null, null) // no half-written picture left behind
          throw e
        }
        promise.resolve(null)
      } catch (e: Exception) {
        promise.reject("save", e.message ?: "unknown error", e)
      } finally {
        conn?.disconnect()
      }
    }
  }
}

class PicturePackage : ReactPackage {
  override fun createNativeModules(context: ReactApplicationContext): List<NativeModule> =
      listOf(PictureModule(context))

  override fun createViewManagers(context: ReactApplicationContext): List<ViewManager<*, *>> = emptyList()
}
