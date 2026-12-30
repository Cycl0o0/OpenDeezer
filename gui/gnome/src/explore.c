#include "explore.h"
#include <glib/gi18n.h>
#include <json-glib/json-glib.h>

typedef void (*Open)(const char *id, const char *name);

static char *text(JsonObject *o, const char *key) {
  JsonNode *n = json_object_get_member(o, key);
  const char *s = n && JSON_NODE_HOLDS_VALUE(n) ? json_node_get_string(n) : NULL;
  return g_strdup(s ? s : "");
}
static JsonArray *array(JsonObject *o, const char *key) {
  JsonNode *n = json_object_get_member(o, key);
  return n && JSON_NODE_HOLDS_ARRAY(n) ? json_node_get_array(n) : NULL;
}

/* "Artist 1", of an album; genres and radios have none. */
static char *first_artist(JsonObject *o) {
  JsonArray *a = array(o, "artists");
  return a && json_array_get_length(a) > 0 ? text(json_array_get_object_element(a, 0), "name") : g_strdup("");
}

static GtkWidget *tile_label(const char *s, const char *css) {
  GtkWidget *l = gtk_label_new(s);
  gtk_label_set_xalign(GTK_LABEL(l), 0.0);
  gtk_label_set_ellipsize(GTK_LABEL(l), PANGO_ELLIPSIZE_END);
  gtk_label_set_max_width_chars(GTK_LABEL(l), 12);
  gtk_widget_add_css_class(l, css);
  return l;
}

static void on_tile(GtkFlowBox *tiles, GtkFlowBoxChild *tile, gpointer open) {
  (void)tiles;
  ((Open)open)(g_object_get_data(G_OBJECT(tile), "id"), g_object_get_data(G_OBJECT(tile), "name"));
}

/* Whether the group has a tile right below (or above) this one. */
static gboolean has_tile(GtkWidget *tiles, GtkWidget *from, gboolean below) {
  graphene_rect_t f, t;
  if (!gtk_widget_compute_bounds(from, tiles, &f)) return FALSE;
  for (GtkWidget *w = from; w; w = below ? gtk_widget_get_next_sibling(w) : gtk_widget_get_prev_sibling(w))
    if (gtk_widget_compute_bounds(w, tiles, &t) && ABS(t.origin.x - f.origin.x) < 1 && t.origin.y != f.origin.y)
      return TRUE;
  return FALSE;
}
/* Down from the last line goes on in the next group, and Up in the one before:
 * the box itself stops at its edges. */
static gboolean on_tiles_key(GtkEventControllerKey *keys, guint key, guint code, GdkModifierType mods,
                             gpointer data) {
  (void)code; (void)data;
  GtkWidget *tiles = gtk_event_controller_get_widget(GTK_EVENT_CONTROLLER(keys));
  GtkWidget *from = gtk_widget_get_focus_child(tiles);
  gboolean down = key == GDK_KEY_Down || key == GDK_KEY_KP_Down;
  if (from && (key == GDK_KEY_Tab || key == GDK_KEY_ISO_Left_Tab) &&
      !(mods & gtk_accelerator_get_default_mod_mask() & ~GDK_SHIFT_MASK)) {
    /* A group is one stop: Tab goes on as from its last tile, Shift+Tab as from its first. */
    gboolean back = key == GDK_KEY_ISO_Left_Tab || (mods & GDK_SHIFT_MASK);
    gtk_widget_grab_focus(back ? gtk_widget_get_first_child(tiles) : gtk_widget_get_last_child(tiles));
    return FALSE;
  }
  if (!from || (mods & gtk_accelerator_get_default_mod_mask()) ||
      (!down && key != GDK_KEY_Up && key != GDK_KEY_KP_Up) || has_tile(tiles, from, down))
    return FALSE;
  GtkWidget *w = tiles;
  do w = down ? gtk_widget_get_next_sibling(w) : gtk_widget_get_prev_sibling(w);
  while (w && !GTK_IS_FLOW_BOX(w));
  return w && gtk_widget_grab_focus(down ? gtk_widget_get_first_child(w) : gtk_widget_get_last_child(w));
}

/* A title over pictures with a name. FALSE when there are none. */
static gboolean add_tiles(GtkWidget *box, const char *title, JsonArray *things, Open open,
                          const ExploreHost *host) {
  guint n = things ? json_array_get_length(things) : 0;
  if (n == 0) return FALSE;
  gtk_box_append(GTK_BOX(box), host->section_title(title));
  GtkWidget *tiles = gtk_flow_box_new();
  gtk_flow_box_set_selection_mode(GTK_FLOW_BOX(tiles), GTK_SELECTION_NONE);
  gtk_flow_box_set_homogeneous(GTK_FLOW_BOX(tiles), TRUE);
  gtk_flow_box_set_min_children_per_line(GTK_FLOW_BOX(tiles), 2);
  gtk_flow_box_set_max_children_per_line(GTK_FLOW_BOX(tiles), 6);
  gtk_accessible_update_property(GTK_ACCESSIBLE(tiles), GTK_ACCESSIBLE_PROPERTY_LABEL, title, -1);
  g_signal_connect(tiles, "child-activated", G_CALLBACK(on_tile), (gpointer)open);
  GtkEventController *keys = gtk_event_controller_key_new();
  gtk_event_controller_set_propagation_phase(keys, GTK_PHASE_CAPTURE);
  g_signal_connect(keys, "key-pressed", G_CALLBACK(on_tiles_key), NULL);
  gtk_widget_add_controller(tiles, keys);
  for (guint i = 0; i < n; i++) {
    JsonObject *o = json_array_get_object_element(things, i);
    char *name = text(o, "name"), *art = text(o, "artworkUrl"), *artist = first_artist(o);
    GtkWidget *column = gtk_box_new(GTK_ORIENTATION_VERTICAL, 4);
    gtk_widget_set_halign(column, GTK_ALIGN_CENTER);
    GtkWidget *pic = host->picture(112);
    host->fetch_picture(GTK_PICTURE(pic), art);
    gtk_box_append(GTK_BOX(column), pic);
    gtk_box_append(GTK_BOX(column), tile_label(name, "heading"));
    if (*artist) gtk_box_append(GTK_BOX(column), tile_label(artist, "dim-label"));
    GtkWidget *tile = gtk_flow_box_child_new();
    gtk_flow_box_child_set_child(GTK_FLOW_BOX_CHILD(tile), column);
    gtk_widget_set_tooltip_text(tile, name); /* the label may be cut short */
    gtk_accessible_update_property(GTK_ACCESSIBLE(tile), GTK_ACCESSIBLE_PROPERTY_LABEL, name, -1);
    g_object_set_data_full(G_OBJECT(tile), "id", text(o, "id"), g_free);
    g_object_set_data_full(G_OBJECT(tile), "name", name, g_free);
    gtk_flow_box_append(GTK_FLOW_BOX(tiles), tile);
    g_free(art); g_free(artist);
  }
  gtk_box_append(GTK_BOX(box), tiles);
  return TRUE;
}

gboolean explore_populate(GtkWidget *box, const char *json, const ExploreHost *host) {
  JsonParser *p = json_parser_new();
  JsonNode *root = json && json_parser_load_from_data(p, json, -1, NULL) ? json_parser_get_root(p) : NULL;
  gboolean any = FALSE;
  if (root && JSON_NODE_HOLDS_OBJECT(root)) {
    JsonObject *o = json_node_get_object(root);
    any |= add_tiles(box, _("Picked by Deezer"), array(o, "albums"), host->open_album, host);
    any |= add_tiles(box, _("Genres"), array(o, "genres"), host->open_genre, host);
    any |= add_tiles(box, _("Radios"), array(o, "stations"), host->open_radio, host);
  }
  g_object_unref(p);
  return any;
}

const char *explore_language(void) {
  static const char *const shown[] = {"ar", "es", "fr", "hi", "ru", "zh", "en", "C"}; /* po/LINGUAS, and none */
  const gchar *const *wanted = g_get_language_names();
  for (guint i = 0; wanted[i]; i++)
    for (guint j = 0; j < G_N_ELEMENTS(shown); j++)
      if (g_str_has_prefix(wanted[i], shown[j]) && !g_ascii_isalpha(wanted[i][strlen(shown[j])]))
        return g_str_equal(shown[j], "C") ? "en" : shown[j];
  return "en";
}
