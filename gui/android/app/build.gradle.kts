import com.android.build.api.variant.FilterConfiguration

plugins {
    id("com.android.application")
    id("org.jetbrains.kotlin.android")
    id("org.jetbrains.kotlin.plugin.compose")
}

val upstreamUpdatesEnabled = providers.gradleProperty("upstreamUpdates")
    .orNull
    ?.toBooleanStrictOrNull()
    ?: true

// Keep this order in sync with F-Droid's VercodeOperation entries. Compatible
// devices can accept more than one ABI, so the preferred ABI needs the larger
// version code. The base versionCode remains the release counter that tooling
// reads and bumps; split APKs append the stable ABI digit below.
val abiVersionCodeOffsets = linkedMapOf(
    "armeabi-v7a" to 1,
    "arm64-v8a" to 2,
    "x86" to 3,
    "x86_64" to 4,
)
val fdroidAbi = providers.gradleProperty("fdroidAbi").orNull
if (fdroidAbi != null && fdroidAbi !in abiVersionCodeOffsets) {
    throw GradleException(
        "Unsupported fdroidAbi '$fdroidAbi'; expected one of ${abiVersionCodeOffsets.keys.joinToString()}",
    )
}
if (fdroidAbi != null && upstreamUpdatesEnabled) {
    throw GradleException("fdroidAbi requires -PupstreamUpdates=false")
}
val abiSplitsEnabled =
    providers.gradleProperty("abiSplits").orNull == "true" || fdroidAbi != null

android {
    namespace = "fr.cyclooo.opendeezer"
    compileSdk = 34

    defaultConfig {
        applicationId = "fr.cyclooo.opendeezer"
        minSdk = 24
        targetSdk = 34
        versionCode = 30
        versionName = "4.1.0"
        buildConfigField("boolean", "ENABLE_UPSTREAM_UPDATES", upstreamUpdatesEnabled.toString())
    }

    // Release signing is driven by env vars set by CI from repo secrets (see
    // .github/workflows/release.yml + docs/ANDROID_SIGNING.md). The keystore is
    // PKCS12; its single password is used for both store and key. CI verifies all
    // inputs before Gradle starts. When absent locally, a plain release build is
    // unsigned so developers can still compile without access to the project key.
    signingConfigs {
        create("release") {
            val ksPath = System.getenv("ANDROID_KEYSTORE_FILE")
            if (ksPath != null && file(ksPath).exists()) {
                storeFile = file(ksPath)
                storeType = "PKCS12"
                storePassword = System.getenv("ANDROID_KEYSTORE_PASSWORD")
                keyAlias = System.getenv("ANDROID_KEY_ALIAS")
                keyPassword = System.getenv("ANDROID_KEY_PASSWORD")
                // Sign with every scheme explicitly. Google's sideload developer
                // verification checks the APK Signature Scheme v2/v3 certificate
                // against the registered developer key, so v2/v3 must be present;
                // v1 stays on for install compatibility on pre-Android-7 devices.
                enableV1Signing = true
                enableV2Signing = true
                enableV3Signing = true
            }
        }
    }

    buildTypes {
        release {
            isMinifyEnabled = false
            proguardFiles(
                getDefaultProguardFile("proguard-android-optimize.txt"),
                "proguard-rules.pro",
            )
            // Sign with the release key only when the keystore env is present (CI
            // with secrets); otherwise leave unsigned so local builds still work.
            if (System.getenv("ANDROID_KEYSTORE_FILE") != null) {
                signingConfig = signingConfigs.getByName("release")
            }
        }
    }

    // Store/release builds can emit one APK per ABI. Normal releases retain a
    // universal APK; an F-Droid build selects exactly one ABI so fdroidserver
    // sees a single output without a custom `output` metadata field.
    splits {
        abi {
            isEnable = abiSplitsEnabled
            reset()
            if (fdroidAbi == null) {
                include(*abiVersionCodeOffsets.keys.toTypedArray())
            } else {
                include(fdroidAbi)
            }
            isUniversalApk = fdroidAbi == null
        }
    }

    // Two form factors from one engine: the touch phone/tablet app and a
    // D-pad-driven Android TV app. Shared code lives in src/main; each flavor
    // supplies its own launcher activity + manifest (src/mobile, src/tv).
    flavorDimensions += "device"
    productFlavors {
        create("mobile") {
            dimension = "device"
        }
        create("tv") {
            dimension = "device"
            applicationIdSuffix = ".tv"
            versionNameSuffix = "-tv"
        }
    }

    compileOptions {
        sourceCompatibility = JavaVersion.VERSION_17
        targetCompatibility = JavaVersion.VERSION_17
    }

    kotlinOptions {
        jvmTarget = "17"
    }

    buildFeatures {
        buildConfig = true
        compose = true
    }

    packaging {
        resources {
            excludes += "/META-INF/{AL2.0,LGPL2.1}"
        }
    }
}

if (abiSplitsEnabled) {
    val baseVersionCode = android.defaultConfig.versionCode
        ?: throw GradleException("Android versionCode must be configured")
    if (baseVersionCode !in 1..209_999_999) {
        throw GradleException("Android base versionCode is outside the ABI-safe range")
    }

    androidComponents.onVariants(
        androidComponents.selector().withBuildType("release"),
    ) { variant ->
        variant.outputs.forEach { output ->
            val abi = output.filters
                .firstOrNull { it.filterType == FilterConfiguration.FilterType.ABI }
                ?.identifier
            val offset = if (abi == null) 0 else abiVersionCodeOffsets.getValue(abi)
            output.versionCode.set(baseVersionCode * 10 + offset)
        }
    }
}

dependencies {
    // OpenDeezer Go engine, bound by gomobile (built by CI into libs/odmobile.aar).
    implementation(files("libs/odmobile.aar"))

    val composeBom = platform("androidx.compose:compose-bom:2024.09.03")
    implementation(composeBom)
    androidTestImplementation(composeBom)

    implementation("androidx.core:core-ktx:1.13.1")
    // MediaSessionCompat + MediaStyle notification for the playback service.
    implementation("androidx.media:media:1.7.0")
    implementation("androidx.activity:activity-compose:1.9.2")
    implementation("androidx.lifecycle:lifecycle-runtime-ktx:2.8.6")
    implementation("androidx.lifecycle:lifecycle-runtime-compose:2.8.6")
    implementation("androidx.lifecycle:lifecycle-viewmodel-compose:2.8.6")

    implementation("androidx.compose.ui:ui")
    implementation("androidx.compose.ui:ui-graphics")
    implementation("androidx.compose.ui:ui-tooling-preview")
    implementation("androidx.compose.foundation:foundation")
    implementation("androidx.compose.material3:material3")
    implementation("androidx.compose.material:material-icons-extended")

    implementation("androidx.navigation:navigation-compose:2.8.0")

    // Foldable posture (FoldingFeature: tabletop/book) for the split layouts.
    implementation("androidx.window:window:1.5.1")

    implementation("io.coil-kt:coil-compose:2.7.0")

    debugImplementation("androidx.compose.ui:ui-tooling")

    // JVM unit tests (./gradlew testMobileDebugUnitTest).
    testImplementation("junit:junit:4.13.2")
}
