#include "rowmarks.h"

typedef struct {
  RowMark    kind;
  GtkWidget *title;
  char      *id;
} Mark;

static GHashTable *marks;   /* the ones on screen: GtkWidget* -> Mark* */
static GHashTable *liked;   /* the caller's */
static char       *playing;

static void mark_free(gpointer p) {
  Mark *m = p;
  g_free(m->id);
  g_free(m);
}

static void mark_show(GtkWidget *w, Mark *m) {
  gboolean on = m->id && *m->id &&
                (m->kind == ROW_MARK_PLAYING ? g_strcmp0(m->id, playing) == 0
                                             : liked && g_hash_table_contains(liked, m->id));
  gtk_widget_set_visible(w, on);
  if (!m->title) return;
  if (on) gtk_widget_add_css_class(m->title, "dz-current");
  else    gtk_widget_remove_css_class(m->title, "dz-current");
}

static void marks_show(RowMark kind) {
  GHashTableIter it;
  gpointer w, m;
  if (!marks) return;
  g_hash_table_iter_init(&it, marks);
  while (g_hash_table_iter_next(&it, &w, &m))
    if (((Mark *)m)->kind == kind) mark_show(w, m);
}

static void on_destroy(GtkWidget *w, gpointer u) {
  (void)u;
  g_hash_table_remove(marks, w);
}

GtkWidget *row_mark_new(RowMark kind, const char *hint, GtkWidget *title) {
  GtkWidget *w = gtk_image_new_from_icon_name(
      kind == ROW_MARK_PLAYING ? "media-playback-start-symbolic" : "emblem-favorite-symbolic");
  gtk_widget_add_css_class(w, kind == ROW_MARK_PLAYING ? "dz-active" : "dim-label");
  gtk_widget_set_tooltip_text(w, hint);
  gtk_accessible_update_property(GTK_ACCESSIBLE(w), GTK_ACCESSIBLE_PROPERTY_LABEL, hint, -1);
  gtk_widget_set_visible(w, FALSE);

  Mark *m = g_new0(Mark, 1);
  m->kind = kind;
  m->title = title;
  if (!marks) marks = g_hash_table_new_full(NULL, NULL, NULL, mark_free);
  g_hash_table_insert(marks, w, m);
  g_signal_connect(w, "destroy", G_CALLBACK(on_destroy), NULL);
  return w;
}

void row_mark_set(GtkWidget *w, const char *id) {
  Mark *m = g_hash_table_lookup(marks, w);
  if (!m) return;
  g_free(m->id);
  m->id = g_strdup(id);
  mark_show(w, m);
}

void row_marks_set_playing(const char *id) {
  if (g_strcmp0(id, playing) == 0) return;
  g_free(playing);
  playing = g_strdup(id);
  marks_show(ROW_MARK_PLAYING);
}

void row_marks_set_liked(GHashTable *ids) {
  liked = ids;
  marks_show(ROW_MARK_LIKED);
}
