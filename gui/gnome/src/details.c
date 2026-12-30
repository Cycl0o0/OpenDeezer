#include "details.h"
#include <glib/gi18n.h>
#include <json-glib/json-glib.h>
#include <stdio.h>
#include "libdeezercore.h"

static DetailsHost host;
void details_init(const DetailsHost *window) { host = *window; }

/* ---- asking the engine, off the main thread ---- */

typedef char *(*Call)(char *id);
typedef void (*Answer)(JsonObject *o, gpointer data); /* NULL: it failed */
typedef struct { Call call; char *id; Answer answer; gpointer data; GDestroyNotify free; } Ask;
static void ask_free(gpointer p) {
  Ask *a = p;
  g_free(a->id);
  if (a->free) a->free(a->data);
  g_free(a);
}
static void ask_worker(GTask *task, gpointer src, gpointer data, GCancellable *c) {
  (void)src; (void)c;
  Ask *a = data;
  char *j = a->call(a->id);
  char *dup = g_strdup(j ? j : "");
  if (j) DZFree(j);
  g_task_return_pointer(task, dup, g_free);
}
static void ask_done(GObject *src, GAsyncResult *res, gpointer data) {
  (void)src; (void)data;
  Ask *a = g_task_get_task_data(G_TASK(res));
  char *json = g_task_propagate_pointer(G_TASK(res), NULL);
  JsonParser *p = json_parser_new();
  JsonNode *root = json_parser_load_from_data(p, json, -1, NULL) ? json_parser_get_root(p) : NULL;
  JsonObject *o = root && JSON_NODE_HOLDS_OBJECT(root) ? json_node_get_object(root) : NULL;
  a->answer(o && !json_object_has_member(o, "error") ? o : NULL, a->data);
  g_object_unref(p);
  g_free(json);
}
/* free is called with data once the answer was handled, on the main thread. */
static void ask(Call call, const char *id, Answer answer, gpointer data, GDestroyNotify free) {
  Ask *a = g_new0(Ask, 1);
  *a = (Ask){call, g_strdup(id), answer, data, free};
  GTask *t = g_task_new(NULL, NULL, ask_done, NULL);
  g_task_set_task_data(t, a, ask_free);
  g_task_run_in_thread(t, ask_worker);
  g_object_unref(t);
}

static const char *text(JsonObject *o, const char *key) {
  JsonNode *n = json_object_get_member(o, key);
  const char *s = n && JSON_NODE_HOLDS_VALUE(n) ? json_node_get_string(n) : NULL;
  return s ? s : "";
}
static gint64 number(JsonObject *o, const char *key) {
  JsonNode *n = json_object_get_member(o, key);
  return n && JSON_NODE_HOLDS_VALUE(n) ? json_node_get_int(n) : 0;
}
static JsonArray *array(JsonObject *o, const char *key) {
  JsonNode *n = json_object_get_member(o, key);
  return n && JSON_NODE_HOLDS_ARRAY(n) ? json_node_get_array(n) : NULL;
}
static guint length(JsonArray *a) { return a ? json_array_get_length(a) : 0; }

/* "Electro, Pop" */
static char *joined(JsonArray *names) {
  GString *s = g_string_new(NULL);
  for (guint i = 0; i < length(names); i++)
    g_string_append_printf(s, "%s%s", s->len ? ", " : "", json_array_get_string_element(names, i));
  return g_string_free(s, FALSE);
}

/* "2001-03-07" the way the listener writes dates. */
static char *long_date(const char *day) {
  int y, m, d;
  GDateTime *t = sscanf(day, "%d-%d-%d", &y, &m, &d) == 3 ? g_date_time_new_utc(y, m, d, 0, 0, 0) : NULL;
  if (!t) return g_strdup(day);
  /* TRANSLATORS: a date such as "March 7, 2001", for g_date_time_format() */
  /* xgettext:no-c-format */
  char *s = g_date_time_format(t, _("%B %-d, %Y"));
  g_date_time_unref(t);
  return s ? s : g_strdup(day);
}

static const char *type_name(const char *type) {
  if (g_str_equal(type, "ep")) return _("EP");
  if (g_str_equal(type, "single")) return _("Single");
  if (g_str_equal(type, "compile")) return _("Compilation");
  return _("Album");
}

/* ---- above a list ---- */

static GHashTable *playlist_covers; /* id -> url */
void playlist_cover_remember(const char *id, const char *url) {
  if (!playlist_covers)
    playlist_covers = g_hash_table_new_full(g_str_hash, g_str_equal, g_free, g_free);
  g_hash_table_replace(playlist_covers, g_strdup(id), g_strdup(url));
}

static GtkWidget *header_label(GtkLabel **l, const char *css, int lines) {
  *l = GTK_LABEL(gtk_label_new(NULL));
  gtk_label_set_xalign(*l, 0.0);
  gtk_label_set_ellipsize(*l, PANGO_ELLIPSIZE_END);
  gtk_label_set_wrap(*l, lines > 1);
  gtk_label_set_lines(*l, lines);
  if (css) gtk_widget_add_css_class(GTK_WIDGET(*l), css);
  return GTK_WIDGET(*l);
}
static GtkWidget *header_button(const char *icon, const char *label, GCallback clicked, gpointer data) {
  GtkWidget *content = adw_button_content_new(), *b = gtk_button_new();
  adw_button_content_set_icon_name(ADW_BUTTON_CONTENT(content), icon);
  adw_button_content_set_label(ADW_BUTTON_CONTENT(content), label);
  adw_button_content_set_can_shrink(ADW_BUTTON_CONTENT(content), TRUE);
  gtk_button_set_child(GTK_BUTTON(b), content);
  g_signal_connect(b, "clicked", clicked, data);
  return b;
}
static void hide_below(AdwBreakpointBin *bin, const char *condition, GtkWidget *w) {
  AdwBreakpoint *bp = adw_breakpoint_new(adw_breakpoint_condition_parse(condition));
  adw_breakpoint_add_setters(bp, G_OBJECT(w), "visible", FALSE, NULL);
  adw_breakpoint_bin_add_breakpoint(bin, bp);
}

GtkWidget *list_with_header_new(ListHeader *h, GtkWidget *rows, GCallback play,
                                GCallback shuffle, gpointer data) {
  GtkWidget *bar = gtk_box_new(GTK_ORIENTATION_HORIZONTAL, 0);
  gtk_widget_set_margin_top(bar, 12);
  gtk_widget_set_margin_bottom(bar, 12);
  gtk_widget_set_margin_start(bar, 16);
  gtk_widget_set_margin_end(bar, 16);

  h->cover = adw_bin_new();
  gtk_box_append(GTK_BOX(bar), h->cover);

  GtkWidget *side = gtk_box_new(GTK_ORIENTATION_VERTICAL, 4);
  gtk_widget_set_valign(side, GTK_ALIGN_CENTER);
  gtk_widget_set_hexpand(side, TRUE);
  gtk_box_append(GTK_BOX(side), header_label(&h->title, "title-2", 1));
  gtk_box_append(GTK_BOX(side), header_label(&h->line, NULL, 1));
  gtk_box_append(GTK_BOX(side), header_label(&h->facts, "caption", 2));
  gtk_widget_add_css_class(GTK_WIDGET(h->facts), "dim-label");
  GtkWidget *buttons = gtk_box_new(GTK_ORIENTATION_HORIZONTAL, 8);
  gtk_widget_set_margin_top(buttons, 4);
  GtkWidget *p = header_button("media-playback-start-symbolic", _("Play"), play, data);
  gtk_widget_add_css_class(p, "suggested-action");
  gtk_box_append(GTK_BOX(buttons), p);
  gtk_box_append(GTK_BOX(buttons),
                 header_button("media-playlist-shuffle-symbolic", _("Shuffle"), shuffle, data));
  h->buttons = GTK_BOX(buttons);
  gtk_box_append(GTK_BOX(side), buttons);
  gtk_box_append(GTK_BOX(bar), side);

  GtkWidget *all = gtk_box_new(GTK_ORIENTATION_VERTICAL, 0);
  gtk_box_append(GTK_BOX(all), bar);
  gtk_box_append(GTK_BOX(all), rows);
  AdwBreakpointBin *bin = ADW_BREAKPOINT_BIN(adw_breakpoint_bin_new());
  gtk_widget_set_size_request(GTK_WIDGET(bin), 300, 60); /* breakpoints need one */
  adw_breakpoint_bin_set_child(bin, all);
  hide_below(bin, "max-width: 400sp", h->cover);
  hide_below(bin, "max-height: 340sp", bar);
  return GTK_WIDGET(bin);
}

/* A new picture each time: a late cover of the list before lands on the old one. */
static void header_cover(ListHeader *h, const char *url) {
  GtkWidget *p = url && *url ? host.picture(112) : NULL;
  adw_bin_set_child(ADW_BIN(h->cover), p);
  if (!p) return;
  gtk_widget_set_margin_end(p, 16);
  host.fetch_picture(GTK_PICTURE(p), url);
}

void list_header_playlist(ListHeader *h, const char *id) {
  h->req++;
  h->album = FALSE;
  header_cover(h, id && playlist_covers ? g_hash_table_lookup(playlist_covers, id) : NULL);
  gtk_label_set_label(h->line, "");
  gtk_widget_set_visible(GTK_WIDGET(h->facts), FALSE);
}

void list_header_tracks(ListHeader *h, guint n, const char *first_cover) {
  if (h->album) { /* its cover is on every song */
    header_cover(h, first_cover);
    return;
  }
  char *s = g_strdup_printf(ngettext("%lld track", "%lld tracks", n), (long long)n);
  gtk_label_set_label(h->line, s);
  g_free(s);
}

typedef struct { ListHeader *h; GtkWidget *owner; guint req; } HeaderAsk;
static void header_ask_free(gpointer p) {
  HeaderAsk *x = p;
  g_object_unref(x->owner);
  g_free(x);
}
static void header_answer(JsonObject *o, gpointer data) {
  HeaderAsk *x = data;
  if (!o || x->req != x->h->req) return;
  JsonArray *artists = array(o, "artists");
  const char *artist = length(artists) ? text(json_array_get_object_element(artists, 0), "name") : "";
  char *line = g_strdup_printf("%s%s%s", type_name(text(o, "type")), *artist ? " · " : "", artist);
  gtk_label_set_label(x->h->line, line);
  g_free(line);

  GPtrArray *facts = g_ptr_array_new_with_free_func(g_free);
  const char *day = text(o, "releaseDate");
  if (*day) g_ptr_array_add(facts, long_date(day));
  gint64 n = number(o, "trackCount"), min = number(o, "durationMs") / 60000;
  if (n > 0)
    g_ptr_array_add(facts, g_strdup_printf(ngettext("%lld track", "%lld tracks", (gulong)n), (long long)n));
  if (min >= 60)
    g_ptr_array_add(facts, g_strdup_printf(_("%lld h %lld min"), (long long)(min / 60), (long long)(min % 60)));
  else if (min > 0)
    g_ptr_array_add(facts, g_strdup_printf(_("%lld min"), (long long)min));
  if (length(array(o, "genres"))) g_ptr_array_add(facts, joined(array(o, "genres")));
  if (*text(o, "label")) g_ptr_array_add(facts, g_strdup(text(o, "label")));
  g_ptr_array_add(facts, NULL);
  char *all = g_strjoinv(" · ", (char **)facts->pdata);
  gtk_label_set_label(x->h->facts, all);
  g_free(all);
  g_ptr_array_unref(facts);
}
void list_header_album(ListHeader *h, GtkWidget *owner, const char *id) {
  list_header_playlist(h, NULL);
  h->album = TRUE;
  gtk_label_set_label(h->line, _("Album"));
  gtk_label_set_label(h->facts, " "); /* keeps its place, so that nothing moves later */
  gtk_widget_set_visible(GTK_WIDGET(h->facts), TRUE);
  HeaderAsk *x = g_new0(HeaderAsk, 1);
  *x = (HeaderAsk){h, g_object_ref(owner), h->req};
  ask(DZAlbumDetailsJSON, id, header_answer, x, header_ask_free);
}

/* ---- from a song to its album ---- */

/* A list does not say which album a song is from: the page opens first, then asks. */
static void go_answer(JsonObject *o, gpointer page) {
  host.fill_album(page, o ? text(o, "albumId") : "");
}
void song_go_to_album(const char *id, const char *album) {
  ask(DZTrackDetailsJSON, id, go_answer, g_object_ref(host.new_album(album)), g_object_unref);
}

/* ---- a song's details ---- */

static const char *credit_name(const char *role) {
  static const struct { const char *role, *name; } names[] = {
      {"composer", N_("Composer")}, {"author", N_("Lyricist")}, {"producer", N_("Producer")},
      {"vocals", N_("Lead vocals")}, {"mixing", N_("Mixing")}, {"mastering", N_("Mastering")}};
  for (guint i = 0; i < G_N_ELEMENTS(names); i++)
    if (g_str_equal(names[i].role, role)) return _(names[i].name);
  return role;
}

static GtkWidget *fact_row(const char *label, const char *value) {
  GtkWidget *row = adw_action_row_new();
  adw_preferences_row_set_use_markup(ADW_PREFERENCES_ROW(row), FALSE);
  adw_preferences_row_set_title(ADW_PREFERENCES_ROW(row), label);
  adw_action_row_set_subtitle(ADW_ACTION_ROW(row), value);
  gtk_widget_add_css_class(row, "property");
  return row;
}
static void on_place_row(AdwActionRow *row, gpointer dialog) {
  /* the page opens under the dialog, which goes and takes the row with it */
  char *id = g_strdup(g_object_get_data(G_OBJECT(row), "id"));
  char *name = g_strdup(adw_action_row_get_subtitle(row));
  gboolean album = g_object_get_data(G_OBJECT(row), "album") != NULL;
  adw_dialog_close(ADW_DIALOG(dialog));
  if (album) host.open_album(id, name);
  else host.open_artist(id);
  g_free(id);
  g_free(name);
}
static GtkWidget *place_row(const char *label, const char *name, const char *id, gboolean album,
                            GtkWidget *dialog) {
  GtkWidget *row = fact_row(label, name), *chev = gtk_image_new_from_icon_name("go-next-symbolic");
  gtk_widget_add_css_class(chev, "dim-label");
  adw_action_row_add_suffix(ADW_ACTION_ROW(row), chev);
  gtk_list_box_row_set_activatable(GTK_LIST_BOX_ROW(row), TRUE);
  g_object_set_data_full(G_OBJECT(row), "id", g_strdup(id), g_free);
  g_object_set_data(G_OBJECT(row), "album", GINT_TO_POINTER(album));
  g_signal_connect(row, "activated", G_CALLBACK(on_place_row), dialog);
  return row;
}

/* A message in place of the page. It takes the focus: Escape needs one to close the dialog. */
static void song_status(GtkWidget *view, const char *msg) {
  GtkWidget *l = gtk_label_new(msg);
  gtk_label_set_selectable(GTK_LABEL(l), TRUE);
  gtk_widget_add_css_class(l, "dim-label");
  adw_toolbar_view_set_content(ADW_TOOLBAR_VIEW(view), l);
  gtk_widget_grab_focus(l);
  gtk_label_select_region(GTK_LABEL(l), 0, 0);
}

static void song_answer(JsonObject *o, gpointer dialog) {
  GtkWidget *view = g_object_get_data(G_OBJECT(dialog), "view");
  if (!o) { song_status(view, _("Couldn't load the details")); return; }
  AdwPreferencesPage *page = ADW_PREFERENCES_PAGE(adw_preferences_page_new());
  AdwPreferencesGroup *g = ADW_PREFERENCES_GROUP(adw_preferences_group_new());
  if (*text(o, "albumId"))
    adw_preferences_group_add(g, place_row(_("Album"), text(o, "albumName"), text(o, "albumId"), TRUE, dialog));
  JsonArray *artists = array(o, "artists");
  for (guint i = 0; i < length(artists); i++) {
    JsonObject *a = json_array_get_object_element(artists, i);
    if (*text(a, "id") && !g_str_equal(text(a, "id"), "0"))
      adw_preferences_group_add(g, place_row(_("Artist"), text(a, "name"), text(a, "id"), FALSE, dialog));
  }
  if (*text(o, "releaseDate")) {
    char *day = long_date(text(o, "releaseDate"));
    adw_preferences_group_add(g, fact_row(_("Release date"), day));
    g_free(day);
  }
  long long track = number(o, "trackNumber"), disc = number(o, "discNumber");
  if (track > 0) {
    char *s = disc > 1 ? g_strdup_printf("%lld-%lld", disc, track) : g_strdup_printf("%lld", track);
    adw_preferences_group_add(g, fact_row(_("Track number"), s));
    g_free(s);
  }
  adw_preferences_page_add(page, g);

  JsonArray *credits = array(o, "credits");
  if (length(credits)) {
    g = ADW_PREFERENCES_GROUP(adw_preferences_group_new());
    adw_preferences_group_set_title(g, _("Credits"));
    for (guint i = 0; i < length(credits); i++) {
      JsonObject *c = json_array_get_object_element(credits, i);
      char *names = joined(array(c, "names"));
      GtkWidget *row = fact_row(credit_name(text(c, "role")), names);
      adw_action_row_set_subtitle_selectable(ADW_ACTION_ROW(row), TRUE);
      adw_preferences_group_add(g, row);
      g_free(names);
    }
    adw_preferences_page_add(page, g);
  }
  adw_toolbar_view_set_content(ADW_TOOLBAR_VIEW(view), GTK_WIDGET(page));
}

void song_details_show(GtkWidget *parent, const char *id, const char *name) {
  AdwDialog *d = adw_dialog_new();
  adw_dialog_set_title(d, _("Song Details"));
  adw_dialog_set_content_width(d, 420);
  adw_dialog_set_content_height(d, 520);
  GtkWidget *view = adw_toolbar_view_new(), *hb = adw_header_bar_new();
  adw_header_bar_set_title_widget(ADW_HEADER_BAR(hb), adw_window_title_new(_("Song Details"), name));
  adw_toolbar_view_add_top_bar(ADW_TOOLBAR_VIEW(view), hb);
  adw_dialog_set_child(d, view);
  g_object_set_data_full(G_OBJECT(d), "view", g_object_ref(view), g_object_unref); /* outlives a closed dialog */
  host.present(d, parent);
  song_status(view, _("Loading…"));
  ask(DZTrackDetailsJSON, id, song_answer, g_object_ref(d), g_object_unref);
}

/* ---- an artist's releases ---- */

enum { RELEASES_SHOWN = 6 }; /* of each type, before "Show all" */

static void on_release_row(GtkListBox *box, GtkListBoxRow *row, gpointer data) {
  (void)data;
  const char *id = g_object_get_data(G_OBJECT(row), "id");
  if (id) {
    host.open_album(id, adw_preferences_row_get_title(ADW_PREFERENCES_ROW(row)));
    return;
  }
  /* "Show all" */
  GtkWidget *next = NULL;
  for (GtkWidget *w = gtk_widget_get_first_child(GTK_WIDGET(box)); w; w = gtk_widget_get_next_sibling(w)) {
    if (gtk_widget_get_visible(w)) continue;
    if (!next) next = w;
    gtk_widget_set_visible(w, TRUE);
    host.fetch_picture(g_object_get_data(G_OBJECT(w), "cover"), g_object_get_data(G_OBJECT(w), "url"));
  }
  if (next) gtk_widget_grab_focus(next);
  gtk_list_box_remove(box, GTK_WIDGET(row));
}

static GtkWidget *release_row(JsonObject *o, gboolean shown) {
  GtkWidget *row = adw_action_row_new(), *cover = host.picture(44);
  gtk_list_box_row_set_activatable(GTK_LIST_BOX_ROW(row), TRUE);
  adw_preferences_row_set_use_markup(ADW_PREFERENCES_ROW(row), FALSE);
  adw_preferences_row_set_title(ADW_PREFERENCES_ROW(row), text(o, "name"));
  char *year = g_strndup(text(o, "releaseDate"), 4);
  if (*year) adw_action_row_set_subtitle(ADW_ACTION_ROW(row), year);
  g_free(year);
  adw_action_row_add_prefix(ADW_ACTION_ROW(row), cover);
  GtkWidget *chev = gtk_image_new_from_icon_name("go-next-symbolic");
  gtk_widget_add_css_class(chev, "dim-label");
  adw_action_row_add_suffix(ADW_ACTION_ROW(row), chev);
  g_object_set_data_full(G_OBJECT(row), "id", g_strdup(text(o, "id")), g_free);
  g_object_set_data_full(G_OBJECT(row), "url", g_strdup(text(o, "artworkUrl")), g_free);
  g_object_set_data(G_OBJECT(row), "cover", cover);
  gtk_widget_set_visible(row, shown);
  if (shown) host.fetch_picture(GTK_PICTURE(cover), text(o, "artworkUrl"));
  return row;
}

static void releases_answer(JsonObject *o, gpointer box) {
  JsonArray *all = o ? array(o, "releases") : NULL;
  if (!length(all)) return;
  GtkWidget *w;
  while ((w = gtk_widget_get_first_child(box))) gtk_box_remove(GTK_BOX(box), w);
  const struct { const char *type, *title; } groups[] = {
      {"album", _("Albums")}, {"ep", _("EPs")}, {"single", _("Singles")}, {"compile", _("Compilations")}};
  for (guint g = 0; g < G_N_ELEMENTS(groups); g++) {
    GtkWidget *list = gtk_list_box_new();
    guint n = 0;
    gtk_list_box_set_selection_mode(GTK_LIST_BOX(list), GTK_SELECTION_NONE);
    gtk_widget_add_css_class(list, "boxed-list");
    g_signal_connect(list, "row-activated", G_CALLBACK(on_release_row), NULL);
    for (guint i = 0; i < length(all); i++) {
      JsonObject *r = json_array_get_object_element(all, i);
      if (g_str_equal(text(r, "type"), groups[g].type))
        gtk_list_box_append(GTK_LIST_BOX(list), release_row(r, n++ < RELEASES_SHOWN));
    }
    if (!n) { g_object_ref_sink(list); g_object_unref(list); continue; }
    if (n > RELEASES_SHOWN) {
      char *count = g_strdup_printf("%u", n);
      GtkWidget *more = adw_action_row_new(), *l = gtk_label_new(count);
      gtk_list_box_row_set_activatable(GTK_LIST_BOX_ROW(more), TRUE);
      adw_preferences_row_set_title(ADW_PREFERENCES_ROW(more), _("Show all"));
      gtk_widget_add_css_class(l, "dim-label");
      adw_action_row_add_suffix(ADW_ACTION_ROW(more), l);
      gtk_list_box_append(GTK_LIST_BOX(list), more);
      g_free(count);
    }
    gtk_box_append(GTK_BOX(box), host.section_title(groups[g].title));
    gtk_box_append(GTK_BOX(box), list);
  }
}
void releases_load(GtkWidget *box, const char *artist_id) {
  ask(DZDiscographyJSON, artist_id, releases_answer, g_object_ref(box), g_object_unref);
}
