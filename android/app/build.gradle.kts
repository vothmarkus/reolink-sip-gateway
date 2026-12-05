plugins {
    id("com.android.application")
}

val parallelInstall = providers.gradleProperty("reolinkParallelInstall").isPresent

android {
    namespace = "de.vothmarkus.reolinksip"
    compileSdk = 36

    defaultConfig {
        applicationId = "de.vothmarkus.reolinksip"
        minSdk = 26
        targetSdk = 36
        versionCode = 8
        versionName = "1.0.1"
        manifestPlaceholders["gatewayLabel"] = "@string/app_name"
    }

    buildFeatures { buildConfig = true }

    signingConfigs {
        getByName("debug") {
            // CI creates/restores this exact file; do not rely on AGP's
            // machine-dependent default Android user-directory location.
            System.getenv("REOLINK_ANDROID_KEYSTORE")?.let { storeFile = file(it) }
        }
    }

    buildTypes {
        debug {
            if (parallelInstall) {
                applicationIdSuffix = ".nvrtest"
                manifestPlaceholders["gatewayLabel"] = "@string/app_name_nvr_test"
            }
        }
        release {
            isMinifyEnabled = false
        }
    }

    compileOptions {
        sourceCompatibility = JavaVersion.VERSION_17
        targetCompatibility = JavaVersion.VERSION_17
    }
}

dependencies {
    implementation(files("libs/reolink-core.aar"))
    testImplementation("junit:junit:4.13.2")
    testImplementation("org.json:json:20240303")
}
