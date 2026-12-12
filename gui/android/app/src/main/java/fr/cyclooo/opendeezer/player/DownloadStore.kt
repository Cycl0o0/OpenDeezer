package fr.cyclooo.opendeezer.player

import android.content.ContentValues
import android.content.Context
import android.net.Uri
import android.os.Build
import android.os.Environment
import android.provider.DocumentsContract
import android.provider.MediaStore
import android.provider.OpenableColumns
import fr.cyclooo.opendeezer.data.Prefs
import java.io.File
import java.io.IOException

/**
 * Puts finished downloads where the user can find them.
 *
 * Under scoped storage the Go engine can't write to shared storage, and a
 * folder picked with the system picker is a content:// tree, not a path it
 * could open. So the engine saves each track into [stagingDir] (app-private,
 * always writable) and [publish] copies it to its final place:
 *  - the folder picked in Settings, when there is one and it is still granted;
 *  - otherwise Music/OpenDeezer through MediaStore (Android 10+, no permission);
 *  - on Android 7–9, the app's own Music/OpenDeezer folder (no permission).
 *
 * Blocking file I/O: call it off the main thread.
 */
class DownloadStore(context: Context) {
    private val app = context.applicationContext
    private val prefs = Prefs(app)

    /** Where the engine writes a download before [publish] moves it. */
    fun stagingDir(): File = File(app.cacheDir, "downloads").apply { mkdirs() }

    /**
     * Copies [file] to the download folder and deletes it from staging.
     * Returns where it landed, for display (e.g. "Music/OpenDeezer/Song.mp3").
     */
    fun publish(file: File): String {
        try {
            if (!file.isFile) throw IOException("downloaded file is missing")
            val picked = prefs.downloadFolder
            if (picked != null) {
                // A revoked grant or a removed SD card shouldn't lose the track:
                // fall back to the default folder.
                runCatching { return toPickedFolder(file, Uri.parse(picked)) }
            }
            return toDefaultFolder(file)
        } finally {
            file.delete()
        }
    }

    private fun toPickedFolder(file: File, tree: Uri): String {
        val resolver = app.contentResolver
        val parent = DocumentsContract.buildDocumentUriUsingTree(tree, DocumentsContract.getTreeDocumentId(tree))
        val doc = DocumentsContract.createDocument(resolver, parent, mimeOf(file), file.name)
            ?: throw IOException("can't create a file in the chosen folder")
        try {
            val out = resolver.openOutputStream(doc) ?: throw IOException("can't write to the chosen folder")
            out.use { o -> file.inputStream().use { it.copyTo(o) } }
        } catch (e: Exception) {
            runCatching { DocumentsContract.deleteDocument(resolver, doc) }
            throw e
        }
        return folderLabel(tree.toString()) + "/" + displayName(doc, file.name)
    }

    // The name the provider actually gave the file: it may append " (1)" when
    // one with the same name already exists.
    private fun displayName(uri: Uri, fallback: String): String = runCatching {
        app.contentResolver.query(uri, arrayOf(OpenableColumns.DISPLAY_NAME), null, null, null)?.use { c ->
            if (c.moveToFirst()) c.getString(0) else null
        }
    }.getOrNull()?.takeIf { it.isNotBlank() } ?: fallback

    private fun toDefaultFolder(file: File): String {
        if (Build.VERSION.SDK_INT >= Build.VERSION_CODES.Q) {
            val resolver = app.contentResolver
            val values = ContentValues().apply {
                put(MediaStore.MediaColumns.DISPLAY_NAME, file.name)
                put(MediaStore.MediaColumns.MIME_TYPE, mimeOf(file))
                put(MediaStore.MediaColumns.RELATIVE_PATH, "${Environment.DIRECTORY_MUSIC}/$FOLDER")
                put(MediaStore.MediaColumns.IS_PENDING, 1)
            }
            val collection = MediaStore.Audio.Media.getContentUri(MediaStore.VOLUME_EXTERNAL_PRIMARY)
            val item = resolver.insert(collection, values)
                ?: throw IOException("can't add the file to Music/$FOLDER")
            try {
                val out = resolver.openOutputStream(item) ?: throw IOException("can't write to Music/$FOLDER")
                out.use { o -> file.inputStream().use { it.copyTo(o) } }
                resolver.update(item, ContentValues().apply { put(MediaStore.MediaColumns.IS_PENDING, 0) }, null, null)
            } catch (e: Exception) {
                runCatching { resolver.delete(item, null, null) }
                throw e
            }
            return "${Environment.DIRECTORY_MUSIC}/$FOLDER/${displayName(item, file.name)}"
        }
        val dir = legacyDir()
        if (!dir.isDirectory && !dir.mkdirs()) throw IOException("can't create ${dir.path}")
        val dest = File(dir, file.name)
        file.copyTo(dest, overwrite = true)
        return dest.absolutePath
    }

    // Android 7–9: the app's own external Music folder, writable without a
    // storage permission (Android/data/<package>/files/Music/OpenDeezer).
    private fun legacyDir(): File =
        File(app.getExternalFilesDir(Environment.DIRECTORY_MUSIC) ?: File(app.filesDir, "Music"), FOLDER)

    /** The default download folder, for display in Settings. */
    fun defaultLabel(): String =
        if (Build.VERSION.SDK_INT >= Build.VERSION_CODES.Q) "${Environment.DIRECTORY_MUSIC}/$FOLDER"
        else legacyDir().absolutePath

    companion object {
        const val FOLDER = "OpenDeezer"

        private fun mimeOf(file: File): String =
            if (file.extension.equals("flac", ignoreCase = true)) "audio/flac" else "audio/mpeg"

        /**
         * A readable name for a folder picked with the system picker: the tree's
         * path on its volume ("Music/Deezer"), prefixed with the volume id when
         * it isn't the internal storage. Falls back to the raw value.
         */
        fun folderLabel(treeUri: String): String = runCatching {
            val id = DocumentsContract.getTreeDocumentId(Uri.parse(treeUri))
            val volume = id.substringBefore(':')
            val path = id.substringAfter(':', "")
            when {
                volume == "primary" -> path.ifBlank { "/" }
                path.isBlank() -> volume
                else -> "$volume/$path"
            }
        }.getOrDefault(treeUri)
    }
}
