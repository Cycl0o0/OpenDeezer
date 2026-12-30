/* Home: the sections Deezer puts together for the listener, a row of covers each. */
#pragma once
#include <adwaita.h>
#include <json-glib/json-glib.h>

/* What they need from the window. */
typedef struct {
  void        (*open_album)(const char *id, const char *name);
  void        (*open_playlist)(const char *id, const char *name);
  void        (*open_podcast)(const char *id, const char *name);
  void        (*open_artist)(const char *id);
  void        (*start_mix)(const char *id);        /* the mix that starts with this song */
  gpointer    (*song)(JsonObject *o);              /* a GObject, for play() */
  void        (*play)(GPtrArray *songs, int index);
  GtkWidget  *(*picture)(int size, gboolean round);
  GdkTexture *(*texture)(const char *url);         /* waits for the network */
  GtkWidget  *(*section_title)(const char *text);
  void        (*loading)(GtkWidget *box);          /* says so in the box */
  gboolean    (*engine_is_ahead)(void);            /* the answer is the next listener's */
} HomeHost;

/* The box the sections are in, the same one for as long as the window: Home can be
 * built again around it. It is hidden when Deezer has none, and the charts take its place. */
GtkWidget *home_picks_init(const HomeHost *window);

/* Asks Deezer, unless its last answer is less than half an hour old. */
void home_picks_load(const char *language);

/* For a row of covers in a page that scrolls. */
void leave_wheel_to_page(GtkWidget *scrolled_row);

/* Another listener: nothing of the one before stays. */
void home_picks_forget(void);
