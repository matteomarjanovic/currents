package currents.module

import android.content.Context
import android.util.Base64
import java.security.KeyStore
import javax.crypto.Cipher
import javax.crypto.spec.GCMParameterSpec
import skip.foundation.ProcessInfo
import skip.keychain.*

internal fun migrateAndroidSession(key: String) {
    val context = ProcessInfo.processInfo.androidContext
    val prefs = context.getSharedPreferences("CAPAWESOME_SECURE_PREFERENCES", Context.MODE_PRIVATE)
    val legacyKey = "currents_auth_token"
    val encoded = prefs.getString(legacyKey, null) ?: return
    if (Keychain.shared.string(forKey = key) == null) {
        val store = KeyStore.getInstance("AndroidKeyStore").apply { load(null) }
        val secret = store.getKey("CAPAWESOME_SECURE_PREFERENCES_KEY", null)
        if (secret != null) {
            val payload = Base64.decode(encoded, Base64.DEFAULT)
            val cipher = Cipher.getInstance("AES/GCM/NoPadding")
            cipher.init(Cipher.DECRYPT_MODE, secret, GCMParameterSpec(128, payload, 0, 12))
            val token = cipher.doFinal(payload, 12, payload.size - 12).toString(Charsets.UTF_8)
            Keychain.shared.set(token, forKey = key)
        }
    }
    check(prefs.edit().remove(legacyKey).commit())
}

internal fun clearLegacyAndroidSession() {
    val context = ProcessInfo.processInfo.androidContext
    val prefs = context.getSharedPreferences("CAPAWESOME_SECURE_PREFERENCES", Context.MODE_PRIVATE)
    check(prefs.edit().remove("currents_auth_token").commit())
}
