import com.android.build.api.variant.FilterConfiguration

plugins {
    id("com.android.application")
}

val appVersionName = System.getenv("MUSICFOX_VERSION_NAME")
    ?.trim()
    ?.removePrefix("v")
    ?.takeIf { it.isNotEmpty() }
    ?: "3.0.0"

val baseVersionCode = System.getenv("MUSICFOX_VERSION_CODE")
    ?.toIntOrNull()
    ?: 30000000

val abiCodeOffsets = mapOf(
    "armeabi-v7a" to 1,
    "arm64-v8a" to 2,
    "x86" to 3,
    "x86_64" to 4
)

android {
    namespace = "com.scluzlep.musicfox"
    compileSdk = 37

    defaultConfig {
        applicationId = "com.scluzlep.musicfox"
        minSdk = 28
        targetSdk = 36
        versionCode = baseVersionCode
        versionName = appVersionName
    }

    splits {
        abi {
            isEnable = true
            reset()
            include("armeabi-v7a", "arm64-v8a", "x86", "x86_64")
            isUniversalApk = true
        }
    }

    packaging {
        jniLibs {
            useLegacyPackaging = false
        }
        resources {
            excludes += listOf(
                "/META-INF/{AL2.0,LGPL2.1}",
                "/META-INF/androidx/**/LICENSE.txt"
            )
        }
    }

    buildTypes {
        release {
            isMinifyEnabled = true
            isShrinkResources = true
            proguardFiles(
                getDefaultProguardFile("proguard-android-optimize.txt"),
                "proguard-rules.pro"
            )
        }
    }

    compileOptions {
        sourceCompatibility = JavaVersion.VERSION_17
        targetCompatibility = JavaVersion.VERSION_17
    }
}

androidComponents {
    onVariants { variant ->
        variant.outputs.forEach { output ->
            val abi = output.filters.find {
                it.filterType == FilterConfiguration.FilterType.ABI
            }?.identifier
            val offset = abiCodeOffsets[abi] ?: 0
            output.versionCode.set(baseVersionCode + offset)
        }
    }
}

dependencies {
    implementation("androidx.core:core:1.15.0")
    implementation("androidx.media:media:1.7.0")
}
