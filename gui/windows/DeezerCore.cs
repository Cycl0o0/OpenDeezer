// P/Invoke bridge to the Go engine (libdeezercore.dll), the SAME C ABI the C++
// front-end called over extern "C". The engine does login, browse, Blowfish
// decrypt, MP3/FLAC decode and WASAPI playback in-process; this file is the
// marshaling boundary only.
//
// Marshaling rules (must match the Go side exactly):
//   * cdecl, all POD params: CallingConvention = Cdecl.
//   * Go returns C strings (UTF-8) that MUST be freed with DZFree. So every
//     char*-returning export is declared returning IntPtr; TakeJson() converts
//     it with Marshal.PtrToStringUTF8 (NOT PtrToStringAnsi -- Go strings are
//     UTF-8) and then calls DZFree, mirroring the C++ TakeJson helper.
//   * char* params are marshalled as UnmanagedType.LPUTF8Str (UTF-8 to match Go).
//   * DZFetch returns unsigned char* + an int* length: declared IntPtr + out int;
//     Fetch() copies the bytes with Marshal.Copy then frees with DZFreeBytes.
//   * long long -> long, double -> double, int -> int.

using System;
using System.Runtime.InteropServices;

namespace OpenDeezer;

internal static class DeezerCore
{
    private const string Dll = "libdeezercore";
    private const CallingConvention Cdecl = CallingConvention.Cdecl;

    // ---- raw exports (mirror libdeezercore.def / the extern "C" block) -------
    [DllImport(Dll, CallingConvention = Cdecl)] internal static extern int DZInit([MarshalAs(UnmanagedType.LPUTF8Str)] string arl);
    [DllImport(Dll, CallingConvention = Cdecl)] internal static extern IntPtr DZLoadARL();
    [DllImport(Dll, CallingConvention = Cdecl)] internal static extern int DZSaveARL([MarshalAs(UnmanagedType.LPUTF8Str)] string arl);
    // Restrict the config directory and credential files to the current user.
    // Modes only; never opens a file. DZInit does this at launch.
    [DllImport(Dll, CallingConvention = Cdecl)] internal static extern void DZTightenConfig();
    // Why the last DZInit(...) returned falsy: 0 ok, 1 ARL expired/invalid, 2 no internet, 3 other.
    [DllImport(Dll, CallingConvention = Cdecl)] internal static extern int DZLoginErrorKind();
    [DllImport(Dll, CallingConvention = Cdecl)] internal static extern IntPtr DZUserID();
    [DllImport(Dll, CallingConvention = Cdecl)] internal static extern IntPtr DZFavoritesJSON();
    [DllImport(Dll, CallingConvention = Cdecl)] internal static extern IntPtr DZListenerKey();
    [DllImport(Dll, CallingConvention = Cdecl)] internal static extern IntPtr DZFlowSessionJSON(
        [MarshalAs(UnmanagedType.LPUTF8Str)] string listener, [MarshalAs(UnmanagedType.LPUTF8Str)] string request);
    [DllImport(Dll, CallingConvention = Cdecl)] internal static extern IntPtr DZRecommendationsJSON(
        [MarshalAs(UnmanagedType.LPUTF8Str)] string listener, [MarshalAs(UnmanagedType.LPUTF8Str)] string request);
    [DllImport(Dll, CallingConvention = Cdecl)] internal static extern long DZPodcastProgressVersion();
    [DllImport(Dll, CallingConvention = Cdecl)] internal static extern IntPtr DZPodcastLibraryJSON(
        [MarshalAs(UnmanagedType.LPUTF8Str)] string listener, [MarshalAs(UnmanagedType.LPUTF8Str)] string request);
    [DllImport(Dll, CallingConvention = Cdecl)] internal static extern IntPtr DZAIContentFilterJSON(
        [MarshalAs(UnmanagedType.LPUTF8Str)] string listener, [MarshalAs(UnmanagedType.LPUTF8Str)] string action);
    [DllImport(Dll, CallingConvention = Cdecl)] internal static extern IntPtr DZLibraryJSON();
    [DllImport(Dll, CallingConvention = Cdecl)] internal static extern IntPtr DZPlaylistInfoJSON([MarshalAs(UnmanagedType.LPUTF8Str)] string id); // {"playlist":{...}}
    [DllImport(Dll, CallingConvention = Cdecl)] internal static extern IntPtr DZLibraryPlaylistsJSON();
    [DllImport(Dll, CallingConvention = Cdecl)] internal static extern IntPtr DZPlaylistFormJSON(
        [MarshalAs(UnmanagedType.LPUTF8Str)] string listener, [MarshalAs(UnmanagedType.LPUTF8Str)] string request);
    [DllImport(Dll, CallingConvention = Cdecl)] internal static extern int DZEditPlaylist(
        [MarshalAs(UnmanagedType.LPUTF8Str)] string listener, [MarshalAs(UnmanagedType.LPUTF8Str)] string action,
        [MarshalAs(UnmanagedType.LPUTF8Str)] string item, [MarshalAs(UnmanagedType.LPUTF8Str)] string value);
    [DllImport(Dll, CallingConvention = Cdecl)] internal static extern int DZSetLibraryFavorite(
        [MarshalAs(UnmanagedType.LPUTF8Str)] string listener, [MarshalAs(UnmanagedType.LPUTF8Str)] string kind,
        [MarshalAs(UnmanagedType.LPUTF8Str)] string id, int on);
    [DllImport(Dll, CallingConvention = Cdecl)] internal static extern IntPtr DZPlaylistTracksJSON([MarshalAs(UnmanagedType.LPUTF8Str)] string id);
    [DllImport(Dll, CallingConvention = Cdecl)] internal static extern IntPtr DZAlbumTracksJSON([MarshalAs(UnmanagedType.LPUTF8Str)] string id);
    [DllImport(Dll, CallingConvention = Cdecl)] internal static extern IntPtr DZSearchJSON([MarshalAs(UnmanagedType.LPUTF8Str)] string q);
    [DllImport(Dll, CallingConvention = Cdecl)] internal static extern int DZPlay([MarshalAs(UnmanagedType.LPUTF8Str)] string trackID, long durationMS);
    [DllImport(Dll, CallingConvention = Cdecl)] internal static extern void DZPause();
    [DllImport(Dll, CallingConvention = Cdecl)] internal static extern void DZResume();
    [DllImport(Dll, CallingConvention = Cdecl)] internal static extern void DZTogglePause();
    [DllImport(Dll, CallingConvention = Cdecl)] internal static extern void DZStop();
    [DllImport(Dll, CallingConvention = Cdecl)] internal static extern void DZSeek(long ms);
    [DllImport(Dll, CallingConvention = Cdecl)] internal static extern int DZState();          // 0 stop 1 load 2 play 3 pause 4 err
    [DllImport(Dll, CallingConvention = Cdecl)] internal static extern long DZPositionMS();
    [DllImport(Dll, CallingConvention = Cdecl)] internal static extern long DZDurationMS();
    [DllImport(Dll, CallingConvention = Cdecl)] internal static extern void DZSetVolume(double v);
    [DllImport(Dll, CallingConvention = Cdecl)] internal static extern double DZVolume();
    [DllImport(Dll, CallingConvention = Cdecl)] internal static extern int DZFinishedCount();
    [DllImport(Dll, CallingConvention = Cdecl)] internal static extern IntPtr DZLastErrorJSON();
    [DllImport(Dll, CallingConvention = Cdecl)] internal static extern void DZFree(IntPtr s);
    [DllImport(Dll, CallingConvention = Cdecl)] internal static extern IntPtr DZFetch([MarshalAs(UnmanagedType.LPUTF8Str)] string url, out int outLen);
    [DllImport(Dll, CallingConvention = Cdecl)] internal static extern void DZFreeBytes(IntPtr p);
    [DllImport(Dll, CallingConvention = Cdecl)] internal static extern void DZSetQuality(int level);   // 0=MP3_128,1=MP3_320,2=FLAC
    [DllImport(Dll, CallingConvention = Cdecl)] internal static extern int DZHighQuality();
    [DllImport(Dll, CallingConvention = Cdecl)] internal static extern int DZQuality();
    [DllImport(Dll, CallingConvention = Cdecl)] internal static extern IntPtr DZFormat();

    // ---- v0.3 additions ------------------------------------------------------
    [DllImport(Dll, CallingConvention = Cdecl)] internal static extern IntPtr DZAccountJSON();
    // Deezer Family: list the switchable profiles / switch the session to one (1 = ok).
    [DllImport(Dll, CallingConvention = Cdecl)] internal static extern IntPtr DZProfilesJSON();
    [DllImport(Dll, CallingConvention = Cdecl)] internal static extern int DZSwitchProfile([MarshalAs(UnmanagedType.LPUTF8Str)] string userID);
    [DllImport(Dll, CallingConvention = Cdecl)] internal static extern IntPtr DZChartsJSON();
    [DllImport(Dll, CallingConvention = Cdecl)] internal static extern IntPtr DZArtistTopJSON([MarshalAs(UnmanagedType.LPUTF8Str)] string id);
    [DllImport(Dll, CallingConvention = Cdecl)] internal static extern IntPtr DZArtistProfileJSON([MarshalAs(UnmanagedType.LPUTF8Str)] string id);
    [DllImport(Dll, CallingConvention = Cdecl)] internal static extern IntPtr DZAlbumDetailsJSON([MarshalAs(UnmanagedType.LPUTF8Str)] string id);
    [DllImport(Dll, CallingConvention = Cdecl)] internal static extern IntPtr DZTrackDetailsJSON([MarshalAs(UnmanagedType.LPUTF8Str)] string id);
    [DllImport(Dll, CallingConvention = Cdecl)] internal static extern IntPtr DZDiscographyJSON([MarshalAs(UnmanagedType.LPUTF8Str)] string id);
    [DllImport(Dll, CallingConvention = Cdecl)] internal static extern IntPtr DZExploreJSON([MarshalAs(UnmanagedType.LPUTF8Str)] string id);
    [DllImport(Dll, CallingConvention = Cdecl)] internal static extern IntPtr DZHomeSectionsJSON([MarshalAs(UnmanagedType.LPUTF8Str)] string lang);
    [DllImport(Dll, CallingConvention = Cdecl)] internal static extern IntPtr DZGenreChartsJSON([MarshalAs(UnmanagedType.LPUTF8Str)] string id);
    [DllImport(Dll, CallingConvention = Cdecl)] internal static extern IntPtr DZStationTracksJSON([MarshalAs(UnmanagedType.LPUTF8Str)] string id);
    [DllImport(Dll, CallingConvention = Cdecl)] internal static extern IntPtr DZSearchMoreJSON([MarshalAs(UnmanagedType.LPUTF8Str)] string query, [MarshalAs(UnmanagedType.LPUTF8Str)] string kind, int index);
    // Calls with a listener are for the one with that DZListenerKey, taken when they asked.
    // Once somebody else is logged in they return 0 or an empty list and do nothing.
    [DllImport(Dll, CallingConvention = Cdecl)] internal static extern IntPtr DZRecentSearchesForJSON([MarshalAs(UnmanagedType.LPUTF8Str)] string listener);
    [DllImport(Dll, CallingConvention = Cdecl)] internal static extern int DZRecentSearchAddFor([MarshalAs(UnmanagedType.LPUTF8Str)] string listener, [MarshalAs(UnmanagedType.LPUTF8Str)] string query);
    [DllImport(Dll, CallingConvention = Cdecl)] internal static extern int DZRecentSearchesClearFor([MarshalAs(UnmanagedType.LPUTF8Str)] string listener);
    [DllImport(Dll, CallingConvention = Cdecl)] internal static extern IntPtr DZLyricsJSON([MarshalAs(UnmanagedType.LPUTF8Str)] string id);
    [DllImport(Dll, CallingConvention = Cdecl)] internal static extern void DZSetReplayGain(int on);
    [DllImport(Dll, CallingConvention = Cdecl)] internal static extern int DZListeningSetting(int option);
    [DllImport(Dll, CallingConvention = Cdecl)] internal static extern int DZSetListeningSetting(int option, int on);
    [DllImport(Dll, CallingConvention = Cdecl)] internal static extern int DZReplayGain();

    // ---- v0.4 additions ------------------------------------------------------
    [DllImport(Dll, CallingConvention = Cdecl)] internal static extern IntPtr DZFlowJSON();
    [DllImport(Dll, CallingConvention = Cdecl)] internal static extern IntPtr DZSearchPodcastsJSON([MarshalAs(UnmanagedType.LPUTF8Str)] string q);
    [DllImport(Dll, CallingConvention = Cdecl)] internal static extern IntPtr DZPodcastEpisodesJSON([MarshalAs(UnmanagedType.LPUTF8Str)] string podcastID);
    [DllImport(Dll, CallingConvention = Cdecl)] internal static extern int DZPlayEpisode([MarshalAs(UnmanagedType.LPUTF8Str)] string episodeID, long durationMS);
    [DllImport(Dll, CallingConvention = Cdecl)] internal static extern IntPtr DZAudioDevicesJSON();
    [DllImport(Dll, CallingConvention = Cdecl)] internal static extern int DZSetAudioDevice([MarshalAs(UnmanagedType.LPUTF8Str)] string id);
    [DllImport(Dll, CallingConvention = Cdecl)] internal static extern IntPtr DZCurrentAudioDevice();
    [DllImport(Dll, CallingConvention = Cdecl)] internal static extern void DZSetGapless(int on);
    [DllImport(Dll, CallingConvention = Cdecl)] internal static extern int DZGapless();
    [DllImport(Dll, CallingConvention = Cdecl)] internal static extern int DZAutoplay();
    [DllImport(Dll, CallingConvention = Cdecl)] internal static extern void DZSetAutoplay(int on);
    [DllImport(Dll, CallingConvention = Cdecl)] internal static extern int DZAutoplayOffered();
    [DllImport(Dll, CallingConvention = Cdecl)] internal static extern IntPtr DZAutoplayOffer();
    [DllImport(Dll, CallingConvention = Cdecl)] internal static extern void DZAnswerAutoplay(int yes);
    [DllImport(Dll, CallingConvention = Cdecl)] internal static extern int DZAutoplayMissCount();
    [DllImport(Dll, CallingConvention = Cdecl)] internal static extern void DZSetCrossfadeMS(int ms);
    [DllImport(Dll, CallingConvention = Cdecl)] internal static extern int DZCrossfadeMS();
    [DllImport(Dll, CallingConvention = Cdecl)] internal static extern double DZEpisodeSpeed();
    [DllImport(Dll, CallingConvention = Cdecl)] internal static extern void DZSetEpisodeSpeed(double speed);
    [DllImport(Dll, CallingConvention = Cdecl)] internal static extern void DZPreload([MarshalAs(UnmanagedType.LPUTF8Str)] string trackID, long durationMS);
    // A pasted Deezer link. Resolve blocks (a short link is followed); free with TakeJson.
    // LooksLikeLink is 1 for one link and 0 for a search. ShareURL is the public page, or "".
    [DllImport(Dll, CallingConvention = Cdecl)] internal static extern IntPtr DZResolveLinkJSON([MarshalAs(UnmanagedType.LPUTF8Str)] string raw);
    [DllImport(Dll, CallingConvention = Cdecl)] internal static extern int DZLooksLikeLink([MarshalAs(UnmanagedType.LPUTF8Str)] string raw);
    [DllImport(Dll, CallingConvention = Cdecl)] internal static extern IntPtr DZShareURL([MarshalAs(UnmanagedType.LPUTF8Str)] string kind, [MarshalAs(UnmanagedType.LPUTF8Str)] string id);

    // ---- OpenDeezer Connect (LAN device transfer) ---------------------------
    [DllImport(Dll, CallingConvention = Cdecl)] internal static extern void DZSetClientInfo([MarshalAs(UnmanagedType.LPUTF8Str)] string client, [MarshalAs(UnmanagedType.LPUTF8Str)] string device);
    [DllImport(Dll, CallingConvention = Cdecl)] internal static extern int DZNewDeviceScan();
    [DllImport(Dll, CallingConvention = Cdecl)] internal static extern IntPtr DZRunDeviceScan(int id, int timeoutMS);
    [DllImport(Dll, CallingConvention = Cdecl)] internal static extern void DZCancelDeviceScan(int id);
    [DllImport(Dll, CallingConvention = Cdecl)] internal static extern int DZConnectDevice([MarshalAs(UnmanagedType.LPUTF8Str)] string addr);
    // 1 when the last DZConnectDevice failed because the host requires pairing.
    [DllImport(Dll, CallingConvention = Cdecl)] internal static extern int DZConnectNeedsPairing();
    // Trade the 6-digit code shown on the device at addr (host:port, the string
    // DZConnectDevice takes) for a session kept for later connects. 1 = paired.
    // Blocking (network) -> call off the UI thread. It only says yes or no.
    [DllImport(Dll, CallingConvention = Cdecl)] internal static extern int DZPairDevice([MarshalAs(UnmanagedType.LPUTF8Str)] string addr, [MarshalAs(UnmanagedType.LPUTF8Str)] string code);
    [DllImport(Dll, CallingConvention = Cdecl)] internal static extern void DZDisconnectDevice();
    [DllImport(Dll, CallingConvention = Cdecl)] internal static extern IntPtr DZConnectedDevice();
    // 1 while the connected device plays its own queue and takes no songs from here, as a
    // player of the tailnet does. Next and Prev move it there and block (network).
    [DllImport(Dll, CallingConvention = Cdecl)] internal static extern int DZConnectedOwnMusic();
    [DllImport(Dll, CallingConvention = Cdecl)] internal static extern void DZDeviceNext();
    [DllImport(Dll, CallingConvention = Cdecl)] internal static extern void DZDevicePrev();
    // Where Connect looks for devices, and the players of the tailnet: the settings of the
    // terminal client. Apply takes the ones that change, and blocks; "" or an English error.
    [DllImport(Dll, CallingConvention = Cdecl)] internal static extern IntPtr DZTailnetStatusJSON();
    [DllImport(Dll, CallingConvention = Cdecl)] internal static extern IntPtr DZApplyTailnetConfig([MarshalAs(UnmanagedType.LPUTF8Str)] string js);
    [DllImport(Dll, CallingConvention = Cdecl)] internal static extern IntPtr DZNowPlayingJSON();

    // ---- v1.0 additions (repeat/shuffle forwarding to connected remote) -----
    [DllImport(Dll, CallingConvention = Cdecl)] internal static extern void DZSetRepeat(int mode);   // 0=off,1=all,2=one
    [DllImport(Dll, CallingConvention = Cdecl)] internal static extern void DZSetShuffle(int on);    // 0/1

    // ---- web remote (phone pairing) ------------------------------------------
    [DllImport(Dll, CallingConvention = Cdecl)] internal static extern void DZWebRemoteSetEnabled(int on);
    [DllImport(Dll, CallingConvention = Cdecl)] internal static extern IntPtr DZWebRemoteInfoJSON();
    [DllImport(Dll, CallingConvention = Cdecl)] internal static extern IntPtr DZWebRemoteQRPNG(out int outLen);

    // ---- remote control (control API / phone remote settings) ---------------
    [DllImport(Dll, CallingConvention = Cdecl)] internal static extern IntPtr DZControlConfigJSON();
    [DllImport(Dll, CallingConvention = Cdecl)] internal static extern void DZSetControlConfig(int enabled, [MarshalAs(UnmanagedType.LPUTF8Str)] string addr, [MarshalAs(UnmanagedType.LPUTF8Str)] string token);
    // Whether other devices must pair with the phone remote's 6-digit code before
    // they can control this one (off by default). DZSetRequirePairing saves it and
    // applies it to the running server; it returns 1 when saved.
    [DllImport(Dll, CallingConvention = Cdecl)] internal static extern int DZRequirePairing();
    [DllImport(Dll, CallingConvention = Cdecl)] internal static extern int DZSetRequirePairing(int on);

    // ---- Home aggregator -------------------------------------------------------
    [DllImport(Dll, CallingConvention = Cdecl)] internal static extern IntPtr DZHomeJSON();

    // ---- update check (GitHub releases; never downloads/installs anything) ---
    [DllImport(Dll, CallingConvention = Cdecl)] internal static extern IntPtr DZCheckUpdateJSON();

    // ---- v1.6 additions (sleep timer) ----------------------------------------
    // Pause after `minutes` (with an auto fade-out) or when the current track ends
    // if endOfTrack != 0. minutes<=0 && endOfTrack==0 cancels.
    [DllImport(Dll, CallingConvention = Cdecl)] internal static extern void DZSetSleepTimer(int minutes, int endOfTrack);
    [DllImport(Dll, CallingConvention = Cdecl)] internal static extern void DZCancelSleepTimer();
    [DllImport(Dll, CallingConvention = Cdecl)] internal static extern int DZSleepTimerActive();      // 1/0
    [DllImport(Dll, CallingConvention = Cdecl)] internal static extern int DZSleepTimerEndOfTrack();   // 1/0
    [DllImport(Dll, CallingConvention = Cdecl)] internal static extern long DZSleepTimerRemainingMS();

    // ---- v1.7 additions (10-band equalizer / mono downmix) --------------------
    // DZEQJSON -> {enabled,mono,preampDb,gainsDb:[10],preset,bands:[10],presets:[...]}.
    // DZSetEQJSON takes a PARTIAL update (every key optional): enabled, mono,
    // preampDb, gainsDb ([10]), preset, band:{index,gainDb}. Returns 1 on success,
    // 0 if any present key failed (unknown preset, bad band index). EQ state +
    // persistence live in the engine (eq.json) -- the app never saves EQ itself.
    [DllImport(Dll, CallingConvention = Cdecl)] internal static extern IntPtr DZEQJSON();
    [DllImport(Dll, CallingConvention = Cdecl)] internal static extern int DZSetEQJSON([MarshalAs(UnmanagedType.LPUTF8Str)] string js);
    // Discard a preloaded next track once it is no longer the deterministic next
    // (shuffle / repeat toggled after a gapless preload was armed).
    [DllImport(Dll, CallingConvention = Cdecl)] internal static extern void DZClearPreload();

    // ---- v1.9 additions (offline track export; PREMIUM-ONLY) -----------------
    [DllImport(Dll, CallingConvention = Cdecl)] internal static extern IntPtr DZDownloadDir();
    [DllImport(Dll, CallingConvention = Cdecl)] internal static extern int DZSetDownloadDir([MarshalAs(UnmanagedType.LPUTF8Str)] string path);
    [DllImport(Dll, CallingConvention = Cdecl)] internal static extern int DZIsPreview();

    // Ad-report opt-out for Deezer Free (Premium has no ads). DZAdsDisabled reports
    // the current state (1 = plays are NOT reported / ads suppressed); DZSetAdsDisabled
    // persists it engine-side and returns 1 on success. See the disclaimer shown next
    // to the Settings toggle -- disabling reporting breaches Deezer's terms of use.
    [DllImport(Dll, CallingConvention = Cdecl)] internal static extern int DZAdsDisabled();
    [DllImport(Dll, CallingConvention = Cdecl)] internal static extern int DZSetAdsDisabled(int disabled);

    // ---- v2.2 additions ------------------------------------------------------
    // Radio mixes: {tracks:[...]} exactly like DZFlowJSON, so the GUI reuses its
    // Flow parsing (Wire.ParseTracks). DZTrackMixJSON keeps the seed track first.
    [DllImport(Dll, CallingConvention = Cdecl)] internal static extern IntPtr DZTrackMixJSON([MarshalAs(UnmanagedType.LPUTF8Str)] string id);
    [DllImport(Dll, CallingConvention = Cdecl)] internal static extern IntPtr DZArtistMixJSON([MarshalAs(UnmanagedType.LPUTF8Str)] string id);
    // Machine-local listening history. DZHistoryRecentJSON returns a BARE JSON
    // array [{trackId,title,artist,album,startedAt,durationPlayedSec}] (newest
    // first; n<=0 = all). DZHistoryStatsJSON returns
    // {topTracks:[{trackId,title,artist,plays,totalSec}],
    //  topArtists:[{artist,plays,totalSec}], totalSeconds:N} over the last
    // sinceDays (<=0 = all). Both free with DZFree.
    [DllImport(Dll, CallingConvention = Cdecl)] internal static extern IntPtr DZHistoryRecentJSON(int n);
    [DllImport(Dll, CallingConvention = Cdecl)] internal static extern IntPtr DZHistoryStatsJSON(int sinceDays);
    // Writes the plays of that period to a file: JSON when its name ends in .json, else
    // CSV. 1 ok, 0 failed.
    [DllImport(Dll, CallingConvention = Cdecl)] internal static extern int DZHistoryExportFor([MarshalAs(UnmanagedType.LPUTF8Str)] string listener, [MarshalAs(UnmanagedType.LPUTF8Str)] string path, int sinceDays);
    // On-disk raw-stream cache budget in MB (media.json; 0 = off).
    // DZSetMediaCacheMB saves the budget and applies it immediately. Returns 1 on success.
    [DllImport(Dll, CallingConvention = Cdecl)] internal static extern int DZMediaCacheMB();
    [DllImport(Dll, CallingConvention = Cdecl)] internal static extern int DZSetMediaCacheMB(int mb);
    // Engine queue sync (GUI queue -> engine, so remote controllers see it on
    // /status and the engine can own auto-advance). DZQueueSet takes a JSON array
    // of tracks ({id,name,durationMs,artistLine,artistId,artists,albumName,
    // artworkUrl,explicit}); only id is required. "[]" clears it. The cursor
    // resets to 0 -> follow with DZQueueSetIndex to point it at the playing row.
    // Once aligned the ENGINE owns natural-finish advance (DZFinishedCount no
    // longer bumps for queue-owned finishes) -- poll DZQueueIndex to keep the GUI
    // cursor aligned. DZQueueSet returns 1 on success, 0 on a parse error;
    // DZQueueIndex returns the engine cursor (-1 when empty/unsynced).
    [DllImport(Dll, CallingConvention = Cdecl)] internal static extern int DZQueueSet([MarshalAs(UnmanagedType.LPUTF8Str)] string js);
    [DllImport(Dll, CallingConvention = Cdecl)] internal static extern void DZQueueSetIndex(int i);
    [DllImport(Dll, CallingConvention = Cdecl)] internal static extern int DZQueueIndex();
    // Content-mutation counter. While casting it is the peer's. Cursor moves do not bump it.
    [DllImport(Dll, CallingConvention = Cdecl)] internal static extern long DZQueueVersion();

    // ---- v3.0 additions (engine-truth transport + liked-ids cache) -----------
    // DZGetRepeat / DZGetShuffle report the ENGINE's current repeat/shuffle state;
    // when casting over Connect these mirror the remote device, so the transport
    // bar reconciles its displayed state from them each poll tick (fixes drift and
    // reflects the remote). DZGetRepeat is a plain string ("off"/"all"/"one",
    // free with DZFree like every char*); DZGetShuffle is 0/1.
    [DllImport(Dll, CallingConvention = Cdecl)] internal static extern IntPtr DZGetRepeat();
    [DllImport(Dll, CallingConvention = Cdecl)] internal static extern int DZGetShuffle();
    // Bare JSON array of the account's favorite track ids (["123",...]); seeds the
    // GUI liked-ids cache so the now-playing heart reflects real library state.
    [DllImport(Dll, CallingConvention = Cdecl)] internal static extern IntPtr DZFavoriteIDsJSON();

    // ---- v3.0 additions (Up-Next queue editing + offline caching) ------------
    // Granular edits applied to the ENGINE queue, which updates its own cursor
    // (and refuses removing the playing row). Read DZQueueJSON afterwards so the
    // GUI always adopts the engine's resulting tracks and cursor.
    //   DZQueueRemove(i)      -- drop the row at index i (refused if i is playing).
    //   DZQueueMove(from,to)  -- relocate the row at `from` to `to`.
    //   DZQueueInsertNext(js) -- insert ONE track (a JSON object with the same
    //                            shape as a DZQueueSet element; only "id" is
    //                            required) right after the current cursor.
    // Void like DZQueueSetIndex (the sibling cursor mutator); all blocking DZ*
    // calls, so the GUI runs them off the UI thread.
    [DllImport(Dll, CallingConvention = Cdecl)] internal static extern int DZQueueRemove(int i);
    [DllImport(Dll, CallingConvention = Cdecl)] internal static extern int DZQueueMove(int from, int to);
    [DllImport(Dll, CallingConvention = Cdecl)] internal static extern int DZQueueInsertNext([MarshalAs(UnmanagedType.LPUTF8Str)] string trackJson);
    // Append (next == 0) or insert-after-current (next != 0) on the device that owns the queue.
    [DllImport(Dll, CallingConvention = Cdecl)] internal static extern int DZQueueAdd([MarshalAs(UnmanagedType.LPUTF8Str)] string id, int next);
    // Play queue row i on the device that owns the queue.
    [DllImport(Dll, CallingConvention = Cdecl)] internal static extern int DZQueueJump(int i);
    // The engine's current queue snapshot as {"version":N,"index":I,"tracks":[...]}.
    [DllImport(Dll, CallingConvention = Cdecl)] internal static extern IntPtr DZQueueJSON();
    // Cache a track for offline playback. Returns malloc'd UTF-8 JSON
    // {"status":"...","key":"<trackId>"} on success or {"error":"..."} on failure
    // (free with DZFree, like every char* export). PREMIUM-ONLY and blocking (per-
    // track network + decrypt) -> call off the UI thread like the single-track
    // download. The returned "key" is the offline track id -> the GUI adds it to its
    // offline-ids set and stamps a "downloaded" glyph on that row.
    [DllImport(Dll, CallingConvention = Cdecl)] internal static extern IntPtr DZDownloadForOffline([MarshalAs(UnmanagedType.LPUTF8Str)] string trackID);

    // ---- v4.0 additions (session restore, cache inspection) ------------------
    // Session restore is offered, never automatic. DZSessionJSON returns
    // {"tracks":[...],"index":I,"positionMs":N} or {} when there is nothing to
    // resume. DZSessionResumeFor loads that queue and plays; adopt DZQueueJSON after.
    [DllImport(Dll, CallingConvention = Cdecl)] internal static extern int DZSessionSave();
    [DllImport(Dll, CallingConvention = Cdecl)] internal static extern IntPtr DZSessionJSON();
    [DllImport(Dll, CallingConvention = Cdecl)] internal static extern int DZSessionResumeFor([MarshalAs(UnmanagedType.LPUTF8Str)] string listener);
    [DllImport(Dll, CallingConvention = Cdecl)] internal static extern int DZSessionClearFor([MarshalAs(UnmanagedType.LPUTF8Str)] string listener);
    [DllImport(Dll, CallingConvention = Cdecl)] internal static extern long DZCacheVersion();
    [DllImport(Dll, CallingConvention = Cdecl)] private static extern IntPtr DZOfflineListenerKey();
    [DllImport(Dll, CallingConvention = Cdecl)] private static extern IntPtr DZOfflineCollectionsJSON(
        [MarshalAs(UnmanagedType.LPUTF8Str)] string owner, [MarshalAs(UnmanagedType.LPUTF8Str)] string request);

    internal static string SavedOwner() => TakeJson(DZOfflineListenerKey());
    internal static string SavedCommand(string owner, string request) => TakeJson(DZOfflineCollectionsJSON(owner, request));
    [DllImport(Dll, CallingConvention = Cdecl)] private static extern IntPtr DZFileExportsJSON(
        [MarshalAs(UnmanagedType.LPUTF8Str)] string owner, [MarshalAs(UnmanagedType.LPUTF8Str)] string request);

    internal static string FileCommand(string owner, string request) => TakeJson(DZFileExportsJSON(owner, request));

    // {"enabled":bool,"bytes":N,"tracks":[{"id","format","bytes","title","artist","durationMs"}]}
    // Needs no login.
    [DllImport(Dll, CallingConvention = Cdecl)] internal static extern IntPtr DZCacheJSON();
    [DllImport(Dll, CallingConvention = Cdecl)] internal static extern int DZCacheRemove([MarshalAs(UnmanagedType.LPUTF8Str)] string trackID);
    [DllImport(Dll, CallingConvention = Cdecl)] internal static extern int DZCacheClear();

    // ---- v4.1 additions (offline start) ----------------------------------------
    // 1 while the engine runs without a Deezer session: the last DZInit found no
    // network (DZLoginErrorKind 2) and no earlier one logged in. DZPlay, DZPreload
    // and the engine queue then play the tracks DZCacheJSON lists and refuse every
    // other one. Calling DZInit again later goes online; what plays keeps playing.
    [DllImport(Dll, CallingConvention = Cdecl)] internal static extern int DZOfflineMode();

    // Library files. The checked-in engine binary does not export these yet.
    // An export runs only after the save picker has returned. A StorageFile
    // with no path is filled from a cache file the engine wrote.
    [DllImport(Dll, CallingConvention = Cdecl)] internal static extern IntPtr DZExportLikesForJSON([MarshalAs(UnmanagedType.LPUTF8Str)] string listener, [MarshalAs(UnmanagedType.LPUTF8Str)] string path, [MarshalAs(UnmanagedType.LPUTF8Str)] string format, [MarshalAs(UnmanagedType.LPUTF8Str)] string name);
    [DllImport(Dll, CallingConvention = Cdecl)] internal static extern IntPtr DZExportBackupForJSON([MarshalAs(UnmanagedType.LPUTF8Str)] string listener, [MarshalAs(UnmanagedType.LPUTF8Str)] string path);
    [DllImport(Dll, CallingConvention = Cdecl)] internal static extern IntPtr DZImportPreviewJSON([MarshalAs(UnmanagedType.LPUTF8Str)] string path);
    [DllImport(Dll, CallingConvention = Cdecl)] internal static extern IntPtr DZImportStatusJSON();
    [DllImport(Dll, CallingConvention = Cdecl)] internal static extern IntPtr DZImportCommitJSON([MarshalAs(UnmanagedType.LPUTF8Str)] string title, long gen);
    [DllImport(Dll, CallingConvention = Cdecl)] internal static extern IntPtr DZRestorePreviewJSON([MarshalAs(UnmanagedType.LPUTF8Str)] string path);
    [DllImport(Dll, CallingConvention = Cdecl)] internal static extern IntPtr DZRestoreStatusJSON();
    [DllImport(Dll, CallingConvention = Cdecl)] internal static extern IntPtr DZRestoreCommitJSON(long gen);

    // ---- helpers -------------------------------------------------------------
    // Own a DZ*JSON / char* result, copy it (UTF-8) and release it with DZFree.
    // Mirrors the C++ TakeJson(char*).
    internal static string TakeJson(IntPtr p)
    {
        if (p == IntPtr.Zero) return "";
        string s = Marshal.PtrToStringUTF8(p) ?? "";
        DZFree(p);
        return s;
    }

    static string ImpexJson(IntPtr p)
    {
        string s = TakeJson(p);
        return string.IsNullOrEmpty(s) ? "{\"error\":\"failed\"}" : s;
    }

    internal static string LibraryExport(string listener, string path, string format) => ImpexJson(DZExportLikesForJSON(listener, path ?? "", format ?? "", ""));
    internal static string LibraryBackup(string listener, string path) => ImpexJson(DZExportBackupForJSON(listener, path ?? ""));
    internal static string LibraryImportPreview(string path) => ImpexJson(DZImportPreviewJSON(path ?? ""));
    internal static string LibraryImportStatus() => ImpexJson(DZImportStatusJSON());
    internal static string LibraryImportCommit(string title, long gen) => ImpexJson(DZImportCommitJSON(title ?? "", gen));
    internal static string LibraryRestorePreview(string path) => ImpexJson(DZRestorePreviewJSON(path ?? ""));
    internal static string LibraryRestoreStatus() => ImpexJson(DZRestoreStatusJSON());
    internal static string LibraryRestoreCommit(long gen) => ImpexJson(DZRestoreCommitJSON(gen));

    // Fetch raw bytes (cover art): copy outLen bytes then free with DZFreeBytes.
    // Mirrors the C++ FetchBytes.
    internal static byte[] Fetch(string url)
    {
        IntPtr p = DZFetch(url, out int len);
        if (p == IntPtr.Zero) return Array.Empty<byte>();
        byte[] data = len > 0 ? new byte[len] : Array.Empty<byte>();
        if (len > 0) Marshal.Copy(p, data, 0, len);
        DZFreeBytes(p);
        return data;
    }

    // ---- typed convenience wrappers (keep MainWindow code clean) ------------
    internal static Account Account() => Wire.ParseAccount(TakeJson(DZAccountJSON()));
    internal static System.Collections.Generic.List<Profile> Profiles() => Wire.ParseProfiles(TakeJson(DZProfilesJSON()));
    internal static System.Collections.Generic.List<Track> Favorites() => Wire.ParseTracks(TakeJson(DZFavoritesJSON()));
    internal static System.Collections.Generic.List<Track> Flow() => Wire.ParseTracks(TakeJson(DZFlowJSON()));
    internal static System.Collections.Generic.List<Track> PlaylistTracks(string id) => Wire.ParseTracks(TakeJson(DZPlaylistTracksJSON(id)));
    internal static System.Collections.Generic.List<Track> AlbumTracks(string id) => Wire.ParseTracks(TakeJson(DZAlbumTracksJSON(id)));
    internal static System.Collections.Generic.List<Playlist> Playlists() => Wire.ParsePlaylists(TakeJson(DZLibraryPlaylistsJSON()));
    internal static ArtistProfile ArtistProfile(string id) => Wire.ParseArtistProfile(TakeJson(DZArtistProfileJSON(id)));
    internal static Lyrics Lyrics(string id) => Wire.ParseLyrics(TakeJson(DZLyricsJSON(id)));

    internal static bool Play(string id, long durMs) => DZPlay(id, durMs) != 0;
    internal static bool PlayEpisode(string id, long durMs) => DZPlayEpisode(id, durMs) != 0;
    internal static bool LooksLikeLink(string raw) => DZLooksLikeLink(raw ?? "") != 0;
    internal static string ResolveLinkJSON(string raw) => TakeJson(DZResolveLinkJSON(raw ?? ""));
    internal static string ShareURL(string kind, string id) => TakeJson(DZShareURL(kind ?? "", id ?? ""));

    internal static string Format() => TakeJson(DZFormat());
    internal static string ConnectedDevice() => TakeJson(DZConnectedDevice());
    internal static string CurrentAudioDevice() => TakeJson(DZCurrentAudioDevice());
    internal static string NowPlaying() => TakeJson(DZNowPlayingJSON());
    internal static string WebRemoteInfo() => TakeJson(DZWebRemoteInfoJSON());
    internal static byte[] WebRemoteQRPng()
    {
        IntPtr p = DZWebRemoteQRPNG(out int len);
        if (p == IntPtr.Zero) return Array.Empty<byte>();
        byte[] data = len > 0 ? new byte[len] : Array.Empty<byte>();
        if (len > 0) Marshal.Copy(p, data, 0, len);
        DZFreeBytes(p);
        return data;
    }
    internal static HomeData Home() => Wire.ParseHome(TakeJson(DZHomeJSON()));
    internal static string ControlConfig() => TakeJson(DZControlConfigJSON());
    internal static EQState EQ() => Wire.ParseEQ(TakeJson(DZEQJSON()));

    internal static string DownloadDir() => TakeJson(DZDownloadDir());
    internal static bool SetDownloadDir(string p) => DZSetDownloadDir(p) == 1;
    internal static bool IsPreview() => DZIsPreview() == 1;

    // Deezer Free ad-report opt-out (see DZAdsDisabled / DZSetAdsDisabled above).
    internal static bool AdsDisabled() => DZAdsDisabled() == 1;
    internal static bool SetAdsDisabled(bool off) => DZSetAdsDisabled(off ? 1 : 0) == 1;

    // {current,latest,hasUpdate,url,notes}; network failure -> HasUpdate=false.
    internal static UpdateInfo CheckUpdate() => Wire.ParseUpdateInfo(TakeJson(DZCheckUpdateJSON()));

    // ---- v2.2 typed wrappers -------------------------------------------------
    // Radio mixes parse exactly like Flow ({tracks:[...]}).
    internal static System.Collections.Generic.List<Track> TrackMix(string id) => Wire.ParseTracks(TakeJson(DZTrackMixJSON(id)));
    internal static System.Collections.Generic.List<Track> ArtistMix(string id) => Wire.ParseTracks(TakeJson(DZArtistMixJSON(id)));
    // Listening history: recent plays (as id-playable Tracks) + aggregate stats.
    internal static System.Collections.Generic.List<Track> HistoryRecent(int n) => Wire.ParseHistoryRecent(TakeJson(DZHistoryRecentJSON(n)));
    internal static HistoryStats HistoryStats(int sinceDays) => Wire.ParseHistoryStats(TakeJson(DZHistoryStatsJSON(sinceDays)));

    // Media (raw-stream) cache budget in MB. SetMediaCacheMB applies it immediately.
    internal static int MediaCacheMB() => DZMediaCacheMB();
    internal static bool SetMediaCacheMB(int mb) => DZSetMediaCacheMB(mb) == 1;

    // ---- v3.0 typed wrappers -------------------------------------------------
    // Engine-truth transport state. Repeat maps the engine string onto the 0/1/2
    // the GUI already uses (off/all/one); anything unexpected falls back to off so
    // the display degrades safely. A numeric string is tolerated too.
    internal static int GetRepeat()
    {
        switch (TakeJson(DZGetRepeat()))
        {
            case "one": case "2": return 2;
            case "all": case "1": return 1;
            default: return 0; // "off" / "" / unknown
        }
    }
    internal static bool GetShuffle() => DZGetShuffle() != 0;
    // Favorite track ids (bare JSON id array) for the liked-ids cache.
    internal static System.Collections.Generic.List<string> FavoriteIDs() => Wire.ParseIdArray(TakeJson(DZFavoriteIDsJSON()));

    // Engine queue read (tracks only, or full snapshot with version + cursor).
    internal static System.Collections.Generic.List<Track> Queue() => Wire.ParseTracks(TakeJson(DZQueueJSON()));
    internal static QueueSnapshot QueueSnapshot() => Wire.ParseQueueSnapshot(TakeJson(DZQueueJSON()));
    // Cache a track for offline playback; returns the raw {"status","key"} /
    // {"error"} JSON (PREMIUM-ONLY, blocking -- call off the UI thread).
    internal static string DownloadForOffline(string id) => TakeJson(DZDownloadForOffline(id));

    internal static void TightenConfig() => DZTightenConfig();
    internal static bool SessionSave() => DZSessionSave() != 0;
    internal static string SessionJSON() => TakeJson(DZSessionJSON());
    internal static bool SessionResume(string listener) => DZSessionResumeFor(listener) != 0;
    internal static string CacheJSON() => TakeJson(DZCacheJSON());
    internal static bool CacheRemove(string id) => DZCacheRemove(id) != 0;
    internal static bool CacheClear() => DZCacheClear() != 0;
    internal static bool ConnectNeedsPairing() => DZConnectNeedsPairing() != 0;
    internal static bool PairDevice(string addr, string code) => DZPairDevice(addr, code) != 0;
    internal static bool ConnectedOwnMusic() => DZConnectedOwnMusic() != 0;
    internal static TailnetSettings Tailnet() => Wire.ParseTailnet(TakeJson(DZTailnetStatusJSON()));
    internal static bool ApplyTailnet(string js) => TakeJson(DZApplyTailnetConfig(js)) == "";
    internal static bool RequirePairing() => DZRequirePairing() != 0;
    internal static bool SetRequirePairing(bool on) => DZSetRequirePairing(on ? 1 : 0) != 0;
    internal static bool OfflineMode() => DZOfflineMode() != 0;
}
