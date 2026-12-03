package currents.module

import android.net.Uri
import android.graphics.Bitmap
import android.graphics.ImageDecoder
import java.io.ByteArrayOutputStream
import kotlin.math.roundToInt
import skip.foundation.Data
import skip.foundation.ProcessInfo

internal fun prepareProfilePhoto(source: String): Data {
    val uri = Uri.parse(source)
    require(uri.scheme == "content")
    val resolver = ProcessInfo.processInfo.androidContext.contentResolver
    val bitmap = ImageDecoder.decodeBitmap(ImageDecoder.createSource(resolver, uri)) { decoder, info, _ ->
        val size = info.size
        val scale = minOf(1.0, 1024.0 / maxOf(size.width, size.height))
        decoder.allocator = ImageDecoder.ALLOCATOR_SOFTWARE
        decoder.setTargetSize((size.width * scale).roundToInt().coerceAtLeast(1),
            (size.height * scale).roundToInt().coerceAtLeast(1))
    }
    val output = ByteArrayOutputStream()
    if (!bitmap.compress(Bitmap.CompressFormat.JPEG, 85, output)) {
        throw AppProblem(message = "Could not read the selected photo.")
    }
    return Data(platformValue = output.toByteArray())
}

internal fun readSharedPhoto(source: String): Data {
    val uri = Uri.parse(source)
    require(uri.scheme == "content")
    val resolver = ProcessInfo.processInfo.androidContext.contentResolver
    val stream = resolver.openInputStream(uri) ?: throw AppProblem(message = "Could not open this photo.")
    return stream.use { input ->
        val output = ByteArrayOutputStream()
        val buffer = ByteArray(16384)
        while (true) {
            val count = input.read(buffer)
            if (count < 0) break
            if (output.size() + count > 20_000_000) {
                throw AppProblem(message = "Choose an image smaller than 20 MB.")
            }
            output.write(buffer, 0, count)
        }
        Data(platformValue = output.toByteArray())
    }
}

internal fun copyPublicLink(url: String) {
    val context = ProcessInfo.processInfo.androidContext
    val clipboard = context.getSystemService(android.content.ClipboardManager::class.java)
    clipboard.setPrimaryClip(android.content.ClipData.newPlainText("Currents", url))
}

internal fun exportPublicImage(data: Data, mime: String, copy: Boolean) {
    val context = ProcessInfo.processInfo.androidContext
    val resolver = context.contentResolver
    val ext = android.webkit.MimeTypeMap.getSingleton().getExtensionFromMimeType(mime) ?: "jpg"
    val name = "currents-" + java.util.UUID.randomUUID() + "." + ext
    if (copy || android.os.Build.VERSION.SDK_INT < 29) {
        val folder = java.io.File(context.cacheDir, "shared-images").apply { mkdirs() }
        val file = java.io.File(folder, name).apply { writeBytes(data.platformValue) }
        val uri = androidx.core.content.FileProvider.getUriForFile(context, context.packageName + ".images", file)
        if (copy) {
            val clipboard = context.getSystemService(android.content.ClipboardManager::class.java)
            clipboard.setPrimaryClip(android.content.ClipData.newUri(resolver, "Currents image", uri))
        } else {
            val intent = android.content.Intent(android.content.Intent.ACTION_SEND).setType(mime)
                .putExtra(android.content.Intent.EXTRA_STREAM, uri)
                .addFlags(android.content.Intent.FLAG_GRANT_READ_URI_PERMISSION)
            context.startActivity(android.content.Intent.createChooser(intent, "Save image").addFlags(android.content.Intent.FLAG_ACTIVITY_NEW_TASK))
        }
        return
    }
    val values = android.content.ContentValues().apply {
        put("_display_name", name)
        put("mime_type", mime)
        put("relative_path", "Pictures/Currents")
        put("is_pending", 1)
    }
    val uri = resolver.insert(android.provider.MediaStore.Images.Media.EXTERNAL_CONTENT_URI, values)
        ?: throw AppProblem(message = "Could not save the image.")
    try {
        val stream = resolver.openOutputStream(uri) ?: throw AppProblem(message = "Could not save the image.")
        stream.use { it.write(data.platformValue) }
        values.clear()
        values.put("is_pending", 0)
        resolver.update(uri, values, null, null)
    } catch (error: Exception) {
        resolver.delete(uri, null, null)
        throw error
    }
}
