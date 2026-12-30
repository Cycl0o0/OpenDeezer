#include "home.h"
#include "details.h"
#include "libdeezercore.h"

static HomeHost host;
static GtkWidget *box;
static char *shown;    /* the answer on screen */
static gboolean asked; /* once, for this listener */
static gint64 asked_at;
static guint req; /* drops the answer to an earlier request */

static char *text(JsonObject *o, const char *key) {
  JsonNode *n = o ? json_object_get_member(o, key) : NULL;
  const char *s = n && JSON_NODE_HOLDS_VALUE(n) ? json_node_get_string(n) : NULL;
  return g_strdup(s ? s : "");
}
static JsonArray *array(JsonObject *o, const char *key) {
  JsonNode *n = o ? json_object_get_member(o, key) : NULL;
  return n && JSON_NODE_HOLDS_ARRAY(n) ? json_node_get_array(n) : NULL;
}
static JsonObject *item(JsonArray *a, guint i) {
  JsonNode *n = a && i < json_array_get_length(a) ? json_array_get_element(a, i) : NULL;
  return n && JSON_NODE_HOLDS_OBJECT(n) ? json_node_get_object(n) : NULL;
}

/* ---- covers: there can be hundreds, and playing a song waits for the same threads ---- */

typedef struct { GtkPicture *pic; char *url; } Cover;
static GQueue covers = G_QUEUE_INIT; /* from the top of the page down */
static int loading;

static void cover_free(gpointer p) {
  Cover *c = p;
  g_object_unref(c->pic);
  g_free(c->url);
  g_free(c);
}
static void cover_worker(GTask *task, gpointer src, gpointer data, GCancellable *cancel) {
  (void)src; (void)cancel;
  g_task_return_pointer(task, host.texture(((Cover *)data)->url), g_object_unref);
}
static void covers_load(void);
static void cover_done(GObject *src, GAsyncResult *res, gpointer data) {
  (void)src; (void)data;
  GdkTexture *tex = g_task_propagate_pointer(G_TASK(res), NULL);
  if (tex) gtk_picture_set_paintable(((Cover *)g_task_get_task_data(G_TASK(res)))->pic, GDK_PAINTABLE(tex));
  g_clear_object(&tex);
  loading--;
  covers_load();
}
static void covers_load(void) {
  while (loading < 6 && !g_queue_is_empty(&covers)) {
    GTask *t = g_task_new(NULL, NULL, cover_done, NULL);
    g_task_set_task_data(t, g_queue_pop_head(&covers), cover_free);
    g_task_run_in_thread(t, cover_worker);
    g_object_unref(t);
    loading++;
  }
}

/* ---- the wheel over a row ---- */

static gboolean on_row_event(GtkEventControllerLegacy *c, GdkEvent *e, gpointer row_scrolls) {
  (void)c;
  if (gdk_event_get_event_type(e) != GDK_SCROLL) return FALSE;
  double x = 0, y = 0;
  GdkScrollDirection way = gdk_scroll_event_get_direction(e);
  if (way == GDK_SCROLL_SMOOTH) gdk_scroll_event_get_deltas(e, &x, &y);
  else if (way == GDK_SCROLL_UP || way == GDK_SCROLL_DOWN) y = 1;
  else x = 1;
  if (x == 0 && y == 0) return FALSE; /* the end of a swipe goes where the swipe went */
  gboolean page = ABS(y) > ABS(x) && !(gdk_event_get_modifier_state(e) & GDK_SHIFT_MASK);
  gtk_event_controller_set_propagation_phase(row_scrolls, page ? GTK_PHASE_NONE : GTK_PHASE_BUBBLE);
  return FALSE;
}
static GtkEventController *wheel_of(GtkWidget *w) {
  GListModel *controllers = gtk_widget_observe_controllers(w);
  GtkEventController *own = NULL;
  for (guint i = 0; !own && i < g_list_model_get_n_items(controllers); i++) {
    GtkEventController *c = g_list_model_get_item(controllers, i);
    if (GTK_IS_EVENT_CONTROLLER_SCROLL(c) && gtk_event_controller_get_propagation_phase(c) == GTK_PHASE_BUBBLE) own = c;
    g_object_unref(c); /* the widget keeps it */
  }
  g_object_unref(controllers);
  return own;
}
/* A row that can go sideways keeps every turn of the wheel, and the page stops under it.
 * So does the bar under its covers. Both are passed over while the wheel goes up or down. */
void leave_wheel_to_page(GtkWidget *scrolled_row) {
  GtkWidget *bar = gtk_scrolled_window_get_hscrollbar(GTK_SCROLLED_WINDOW(scrolled_row));
  GtkEventController *own[] = {wheel_of(scrolled_row), wheel_of(gtk_widget_get_first_child(bar))};
  GtkEventController *first = gtk_event_controller_legacy_new();
  gtk_event_controller_set_propagation_phase(first, GTK_PHASE_CAPTURE);
  for (guint i = 0; i < G_N_ELEMENTS(own); i++)
    if (own[i]) g_signal_connect(first, "event", G_CALLBACK(on_row_event), own[i]);
  gtk_widget_add_controller(scrolled_row, first);
}

/* ---- the sections ---- */

static void clear(void) {
  g_queue_clear_full(&covers, cover_free);
  for (GtkWidget *w; (w = gtk_widget_get_first_child(box));) gtk_box_remove(GTK_BOX(box), w);
}

static void on_card(GtkFlowBox *row, GtkFlowBoxChild *card, gpointer songs) {
  (void)row;
  const char *type = g_object_get_data(G_OBJECT(card), "type");
  const char *id = g_object_get_data(G_OBJECT(card), "id"), *name = g_object_get_data(G_OBJECT(card), "name");
  if (g_str_equal(type, "track"))
    host.play(songs, GPOINTER_TO_INT(g_object_get_data(G_OBJECT(card), "index")));
  else if (g_str_equal(type, "mix")) host.start_mix(id);
  else if (g_str_equal(type, "album")) host.open_album(id, name);
  else if (g_str_equal(type, "playlist")) host.open_playlist(id, name);
  else if (g_str_equal(type, "podcast")) host.open_podcast(id, name);
  else if (g_str_equal(type, "artist")) host.open_artist(id);
}

/* A row is one stop, however many covers it has: Left and Right go along them, Tab, Up and
 * Down to the next row, or to what stands above and below the sections. */
static gboolean on_row_key(GtkEventControllerKey *keys, guint key, guint code, GdkModifierType mods, gpointer data) {
  (void)code; (void)data;
  gboolean down = key == GDK_KEY_Tab || key == GDK_KEY_Down || key == GDK_KEY_KP_Down;
  gboolean shift = mods & GDK_SHIFT_MASK;
  if ((!down && key != GDK_KEY_ISO_Left_Tab && key != GDK_KEY_Up && key != GDK_KEY_KP_Up) ||
      (mods & gtk_accelerator_get_default_mod_mask() & ~GDK_SHIFT_MASK) ||
      (shift && key != GDK_KEY_ISO_Left_Tab && key != GDK_KEY_Tab))
    return FALSE;
  if (key == GDK_KEY_Tab && shift) down = FALSE;
  GtkWidget *from = gtk_widget_get_ancestor(gtk_event_controller_get_widget(GTK_EVENT_CONTROLLER(keys)),
                                            GTK_TYPE_SCROLLED_WINDOW);
  for (int level = 0; from && level < 2; level++, from = box)
    for (GtkWidget *w = from; (w = down ? gtk_widget_get_next_sibling(w) : gtk_widget_get_prev_sibling(w));)
      if (gtk_widget_child_focus(w, GTK_DIR_TAB_FORWARD)) return TRUE;
  return FALSE;
}

static void add_line(GtkWidget *column, const char *s, const char *css) {
  GtkWidget *l = gtk_label_new(s);
  gtk_label_set_xalign(GTK_LABEL(l), 0.0);
  gtk_label_set_ellipsize(GTK_LABEL(l), PANGO_ELLIPSIZE_END);
  gtk_label_set_max_width_chars(GTK_LABEL(l), 13);
  gtk_widget_add_css_class(l, css);
  gtk_box_append(GTK_BOX(column), l);
}

static GtkWidget *card_new(const char *type, JsonObject *o) {
  char *name = text(o, "name"), *url = text(o, "artworkUrl"), *id = text(o, "id");
  char *under = g_str_equal(type, "track")      ? text(o, "artistLine")
                : g_str_equal(type, "album")    ? text(item(array(o, "artists"), 0), "name")
                : g_str_equal(type, "playlist") ? text(o, "owner")
                                                : g_strdup("");
  if (g_str_equal(type, "playlist")) playlist_cover_remember(id, url);
  GtkWidget *column = gtk_box_new(GTK_ORIENTATION_VERTICAL, 6);
  GtkWidget *pic = host.picture(96, g_str_equal(type, "artist"));
  gtk_widget_set_halign(pic, GTK_ALIGN_START); /* square, whatever the width of the text */
  gtk_box_append(GTK_BOX(column), pic);
  if (*url) {
    Cover *c = g_new0(Cover, 1);
    c->pic = g_object_ref(GTK_PICTURE(pic));
    c->url = g_strdup(url);
    g_queue_push_tail(&covers, c);
  }
  add_line(column, name, "heading");
  add_line(column, *under ? under : " ", "dim-label"); /* always, or its cover sits lower than the others */

  GtkWidget *card = gtk_flow_box_child_new();
  gtk_flow_box_child_set_child(GTK_FLOW_BOX_CHILD(card), column);
  gtk_widget_set_tooltip_text(card, name); /* the label may be cut short */
  char *spoken = *under ? g_strdup_printf("%s, %s", name, under) : g_strdup(name);
  gtk_accessible_update_property(GTK_ACCESSIBLE(card), GTK_ACCESSIBLE_PROPERTY_LABEL, spoken, -1);
  g_object_set_data(G_OBJECT(card), "type", (gpointer)type);
  g_object_set_data_full(G_OBJECT(card), "id", id, g_free);
  g_object_set_data_full(G_OBJECT(card), "name", name, g_free);
  g_free(spoken); g_free(under); g_free(url);
  return card;
}

/* Every kind of card there is; the engine sends no other. */
static const char *kind(JsonObject *card) {
  static const char *const kinds[] = {"track", "album", "artist", "playlist", "podcast"};
  char *type = text(card, "type");
  const char *found = NULL;
  for (guint i = 0; i < G_N_ELEMENTS(kinds); i++)
    if (g_str_equal(type, kinds[i])) found = kinds[i];
  g_free(type);
  return found;
}

static void add_section(JsonObject *section) {
  JsonArray *cards = array(section, "cards");
  guint n_cards = cards ? json_array_get_length(cards) : 0;
  if (n_cards == 0) return;
  char *name = text(section, "title");
  GtkWidget *title = host.section_title(name);
  gtk_label_set_ellipsize(GTK_LABEL(title), PANGO_ELLIPSIZE_END);
  gtk_box_append(GTK_BOX(box), title);

  GtkWidget *rail = g_object_new(GTK_TYPE_FLOW_BOX, "selection-mode", GTK_SELECTION_NONE, "homogeneous", TRUE,
                                 "min-children-per-line", n_cards, "max-children-per-line", n_cards,
                                 "column-spacing", 8, "halign", GTK_ALIGN_START, "margin-bottom", 8, NULL);
  gtk_accessible_update_property(GTK_ACCESSIBLE(rail), GTK_ACCESSIBLE_PROPERTY_LABEL, name, -1);
  GPtrArray *songs = g_ptr_array_new_with_free_func(g_object_unref); /* a song plays among those of its section */
  g_object_set_data_full(G_OBJECT(rail), "songs", songs, (GDestroyNotify)g_ptr_array_unref);
  for (guint i = 0; i < n_cards; i++) {
    const char *type = item(cards, i) ? kind(item(cards, i)) : NULL;
    JsonNode *n = type ? json_object_get_member(item(cards, i), type) : NULL;
    if (!n || !JSON_NODE_HOLDS_OBJECT(n)) continue;
    GtkWidget *card = card_new(type, json_node_get_object(n));
    if (g_str_equal(type, "track") && json_object_get_boolean_member_with_default(item(cards, i), "mix", FALSE)) {
      g_object_set_data(G_OBJECT(card), "type", "mix"); /* the songs of the row are not its queue */
    } else if (g_str_equal(type, "track")) {
      g_object_set_data(G_OBJECT(card), "index", GINT_TO_POINTER((int)songs->len));
      g_ptr_array_add(songs, host.song(json_node_get_object(n)));
    }
    gtk_flow_box_append(GTK_FLOW_BOX(rail), card);
  }
  g_signal_connect(rail, "child-activated", G_CALLBACK(on_card), songs);
  GtkEventController *keys = gtk_event_controller_key_new();
  gtk_event_controller_set_propagation_phase(keys, GTK_PHASE_CAPTURE);
  g_signal_connect(keys, "key-pressed", G_CALLBACK(on_row_key), NULL);
  gtk_widget_add_controller(rail, keys);
  GtkWidget *scroll = gtk_scrolled_window_new();
  gtk_scrolled_window_set_policy(GTK_SCROLLED_WINDOW(scroll), GTK_POLICY_AUTOMATIC, GTK_POLICY_NEVER);
  gtk_scrolled_window_set_child(GTK_SCROLLED_WINDOW(scroll), rail);
  leave_wheel_to_page(scroll);
  gtk_box_append(GTK_BOX(box), scroll);
  g_free(name);
}

/* ---- the answer ---- */

static void sections_worker(GTask *task, gpointer src, gpointer language, GCancellable *cancel) {
  (void)src; (void)cancel;
  char *json = DZHomeSectionsJSON(language);
  g_task_return_pointer(task, g_strdup(json), g_free);
  if (json) DZFree(json);
}
static void sections_done(GObject *src, GAsyncResult *res, gpointer number) {
  (void)src;
  char *json = g_task_propagate_pointer(G_TASK(res), NULL);
  if (GPOINTER_TO_UINT(number) != req || host.engine_is_ahead()) { g_free(json); return; }
  JsonParser *p = json_parser_new();
  JsonNode *root = json && json_parser_load_from_data(p, json, -1, NULL) ? json_parser_get_root(p) : NULL;
  JsonArray *sections = root && JSON_NODE_HOLDS_OBJECT(root) ? array(json_node_get_object(root), "sections") : NULL;
  if (!sections) {
    asked_at = 0; /* the next visit asks again; what is there stays */
    if (!shown) gtk_widget_set_visible(box, FALSE);
  } else if (g_strcmp0(json, shown) != 0) { /* else the rows stay as the listener left them */
    clear();
    g_free(shown);
    shown = g_steal_pointer(&json);
    for (guint i = 0; i < json_array_get_length(sections); i++)
      if (item(sections, i)) add_section(item(sections, i));
    gtk_widget_set_visible(box, json_array_get_length(sections) > 0);
    covers_load();
  }
  g_object_unref(p);
  g_free(json);
}

void home_picks_load(const char *language) {
  if (asked_at && g_get_monotonic_time() - asked_at < 30 * 60 * G_USEC_PER_SEC) return;
  asked_at = g_get_monotonic_time();
  if (!asked) {
    host.loading(box);
    gtk_widget_set_visible(box, TRUE);
  }
  asked = TRUE;
  GTask *t = g_task_new(NULL, NULL, sections_done, GUINT_TO_POINTER(++req));
  g_task_set_task_data(t, g_strdup(language), g_free);
  g_task_run_in_thread(t, sections_worker);
  g_object_unref(t);
}

void home_picks_forget(void) {
  req++;
  asked = FALSE;
  asked_at = 0;
  g_clear_pointer(&shown, g_free);
  clear();
}

GtkWidget *home_picks_init(const HomeHost *window) {
  host = *window;
  box = g_object_ref_sink(gtk_box_new(GTK_ORIENTATION_VERTICAL, 8));
  return box;
}
