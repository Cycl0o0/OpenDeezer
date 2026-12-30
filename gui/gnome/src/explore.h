/* Explore: genres, radios and albums to browse without typing a search. */
#pragma once
#include <adwaita.h>

/* What the page needs from the window. */
typedef struct {
  void       (*open_album)(const char *id, const char *name);
  void       (*open_genre)(const char *id, const char *name);
  void       (*open_radio)(const char *id, const char *name);
  GtkWidget *(*picture)(int size);
  void       (*fetch_picture)(GtkPicture *pic, const char *url);
  GtkWidget *(*section_title)(const char *text);
} ExploreHost;

/* Fills box from the engine's answer. FALSE: there is nothing in it. */
gboolean explore_populate(GtkWidget *box, const char *json, const ExploreHost *host);

/* The language the app shows, for the names of genres and radios. */
const char *explore_language(void);
