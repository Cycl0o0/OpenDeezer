package fr.cyclooo.opendeezer.ui

import android.webkit.WebResourceRequest
import android.webkit.WebResourceResponse
import android.webkit.WebView
import android.webkit.WebViewClient
import java.io.ByteArrayInputStream

/**
 * WebViewClient for Deezer's login page that keeps the page's advertising,
 * analytics and A/B-testing hosts from being contacted.
 *
 * The page is Deezer's own and loads those third parties on first display,
 * before the user does anything. None of them is needed to sign in, so their
 * sub-resources (scripts, pixels, frames, requests) get an empty response.
 * Top-level navigations are left alone, so a "Continue with …" button that
 * opens a provider's sign-in page still works.
 */
open class LoginWebViewClient : WebViewClient() {
    override fun shouldInterceptRequest(view: WebView?, request: WebResourceRequest?): WebResourceResponse? {
        if (request != null && !request.isForMainFrame && LoginTrackers.isBlocked(request.url?.host)) {
            return WebResourceResponse("text/plain", "utf-8", 204, "No Content", emptyMap(), ByteArrayInputStream(ByteArray(0)))
        }
        return super.shouldInterceptRequest(view, request)
    }
}

/** The hosts [LoginWebViewClient] blocks: a host or any of its subdomains. */
object LoginTrackers {
    private val hosts = listOf(
        // Google advertising and analytics
        "googlesyndication.com",
        "googletagmanager.com",
        "googletagservices.com",
        "google-analytics.com",
        "analytics.google.com",
        "googleadservices.com",
        "doubleclick.net",
        // Meta pixel and SDK
        "facebook.net",
        "facebook.com",
        // Analytics pipelines and in-page surveys loaded once cookies are accepted
        "segment.com",
        "segment.io",
        "segmentapis.com",
        "survicate.com",
        "survicate-cdn.com",
        // A/B testing and other ad or measurement networks
        "kameleoon.io",
        "kameleoon.eu",
        "bat.bing.com",
        "analytics.tiktok.com",
        "criteo.com",
        "criteo.net",
        "adnxs.com",
        "amazon-adsystem.com",
        "scorecardresearch.com",
        "hotjar.com",
    )

    fun isBlocked(host: String?): Boolean {
        val h = host?.lowercase()?.trimEnd('.') ?: return false
        return hosts.any { h == it || h.endsWith(".$it") }
    }
}
