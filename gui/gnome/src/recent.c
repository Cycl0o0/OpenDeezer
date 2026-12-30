#include "recent.h"

#include <glib/gi18n.h>
#include <json-glib/json-glib.h>

#include "libdeezercore.h"

static void on_row(GtkListBox *box, GtkListBoxRow *row, gpointer data) {
  const RecentHost *host = data;
  if (g_object_get_data(G_OBJECT(row), "clear")) {
    DZRecentSearchesClearFor(g_object_get_data(G_OBJECT(box), "listener"));
    host->cleared();
    return;
  }
  /* the row goes away with the list, and its title with it */
  char *text = g_strdup(adw_preferences_row_get_title(ADW_PREFERENCES_ROW(row)));
  host->search(text);
  g_free(text);
}

static GtkWidget *add_row(GtkWidget *list, const char *title, const char *icon) {
  GtkWidget *row = adw_action_row_new(), *image = gtk_image_new_from_icon_name(icon);
  gtk_list_box_row_set_activatable(GTK_LIST_BOX_ROW(row), TRUE);
  adw_preferences_row_set_use_markup(ADW_PREFERENCES_ROW(row), FALSE);
  adw_preferences_row_set_title(ADW_PREFERENCES_ROW(row), title);
  adw_action_row_set_title_lines(ADW_ACTION_ROW(row), 1);
  gtk_widget_add_css_class(image, "dim-label");
  adw_action_row_add_prefix(ADW_ACTION_ROW(row), image);
  gtk_list_box_append(GTK_LIST_BOX(list), row);
  return row;
}

void recent_searches_fill(GtkWidget *box, const RecentHost *host, const char *listener) {
  char *json = DZRecentSearchesForJSON((char *)listener);
  JsonParser *p = json_parser_new();
  JsonNode *root = json && json_parser_load_from_data(p, json, -1, NULL) ? json_parser_get_root(p) : NULL;
  JsonNode *kept = root && JSON_NODE_HOLDS_OBJECT(root) ? json_object_get_member(json_node_get_object(root), "searches") : NULL;
  JsonArray *all = kept && JSON_NODE_HOLDS_ARRAY(kept) ? json_node_get_array(kept) : NULL;
  if (all && json_array_get_length(all)) {
    GtkWidget *list = gtk_list_box_new();
    gtk_list_box_set_selection_mode(GTK_LIST_BOX(list), GTK_SELECTION_NONE);
    gtk_widget_add_css_class(list, "boxed-list");
    g_object_set_data_full(G_OBJECT(list), "listener", g_strdup(listener), g_free);
    for (guint i = 0; i < json_array_get_length(all); i++)
      add_row(list, json_array_get_string_element(all, i), "document-open-recent-symbolic");
    g_object_set_data(G_OBJECT(add_row(list, _("Clear recent searches"), "edit-clear-all-symbolic")), "clear", list);
    g_signal_connect(list, "row-activated", G_CALLBACK(on_row), (gpointer)host);
    gtk_box_append(GTK_BOX(box), host->section_title(_("Recent searches")));
    gtk_box_append(GTK_BOX(box), list);
  }
  g_object_unref(p);
  if (json) DZFree(json);
}
