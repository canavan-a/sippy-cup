package com.sippycupapp

import android.app.Application
import com.facebook.react.PackageList
import com.facebook.react.ReactApplication
import com.facebook.react.ReactHost
import com.facebook.react.ReactNativeApplicationEntryPoint.loadReactNative
import com.facebook.react.ReactNativeHost
import com.facebook.react.ReactPackage
import com.facebook.react.defaults.DefaultReactHost.getDefaultReactHost
import com.facebook.react.defaults.DefaultReactNativeHost
import com.facebook.react.modules.network.OkHttpClientFactory
import com.facebook.react.modules.network.OkHttpClientProvider
import com.oney.WebRTCModule.WebRTCModuleOptions
import org.webrtc.audio.JavaAudioDeviceModule

class MainApplication : Application(), ReactApplication {

  override val reactNativeHost: ReactNativeHost =
      object : DefaultReactNativeHost(this) {
        override fun getPackages(): List<ReactPackage> =
            PackageList(this).packages.apply {
              addAll(Flavor.packages())
              add(DistributionPackage())
              add(CallPackage())
              add(PicturePackage())
              add(AudioPackage())
            }

        override fun getJSMainModuleName(): String = "index"

        override fun getUseDeveloperSupport(): Boolean = BuildConfig.DEBUG

        override val isNewArchEnabled: Boolean = BuildConfig.IS_NEW_ARCHITECTURE_ENABLED
        override val isHermesEnabled: Boolean = BuildConfig.IS_HERMES_ENABLED
      }

  override val reactHost: ReactHost
    get() = getDefaultReactHost(applicationContext, reactNativeHost)

  override fun onCreate() {
    super.onCreate()
    // Call audio through Android's low-latency playback path (the default is
    // the deep-buffered one). Read when the WebRTC module is made.
    WebRTCModuleOptions.getInstance().audioDeviceModule =
        JavaAudioDeviceModule.builder(this)
            .setEnableVolumeLogger(false)
            .setUseLowLatency(true)
            .createAudioDeviceModule()
    // The app's requests share a pool that a call can empty when the phone
    // changes networks (CallModule.freshConnections).
    OkHttpClientProvider.setOkHttpClientFactory(
        OkHttpClientFactory {
          OkHttpClientProvider.createClientBuilder(this).connectionPool(CallModule.connections).build()
        })
    loadReactNative(this)
  }
}
