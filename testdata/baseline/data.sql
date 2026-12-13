-- Deliberately independent of today's Go constructors and generated queries.
INSERT INTO
  artists(id,name) VALUES(1,'Artist'),
  (2,'Composer');
INSERT INTO
  albums(id,artist_id,name) VALUES(1,1,'Album');
INSERT INTO
  tracks(uuid,artist_id,album_id,composer_id,title,file_name,file_path,file_size,tempo,duration,"key")
  VALUES('track',1,1,2,'Track','Track.mp3','Artist/Album/Track.mp3',8,12345,180,'7A');
INSERT INTO
  catalogs(id,uuid,kind,name,source_uri) VALUES(1,'source','rekordbox_export','Source','rekordbox-usb://source');
INSERT INTO
  catalog_tracks(uuid,catalog_uuid,track_uuid,provider,file_path,file_uri,title,external_ids)
  VALUES('observation','source','track','rekordbox','/Contents/original.mp3','rekordbox-usb://source/Contents/original.mp3','Original title','{"content_id":"17"}');
INSERT INTO
  catalog_tracks(uuid,catalog_uuid,track_uuid,provider,title)
  VALUES('duplicate','source','track','rekordbox','Duplicate observation');
INSERT INTO
  catalog_playlists(uuid,catalog_uuid,kind,name,position) VALUES('folder','source','folder','Folder',0);
INSERT INTO
  catalog_playlists(uuid,catalog_uuid,kind,name,parent_uuid,position)
  VALUES('playlist','source','playlist','Playlist','folder',0);
INSERT INTO
  catalog_playlist_tracks VALUES('observation','source','playlist',0),
  ('duplicate','source','playlist',1),
  ('observation','source','playlist',2);
INSERT INTO
  analyses(id,uuid,track_uuid,provider,selected) VALUES(1,'analysis','track','rekordbox',1),
  (2,'alternate','track','other',0);
INSERT INTO
  cues(analysis_id,cue_index,kind,time_ms,comment) VALUES(1,0,'hot_cue',1234,'Keep me');
INSERT INTO
  beats VALUES(1,'[[1,12345,0],[2,12345,486]]');
INSERT INTO
  waveforms(analysis_id,waveform_id,kind,data) VALUES(1,0,'preview',X'0123ABCD');
INSERT INTO
  phrases(analysis_id,phrase_index,beat,kind) VALUES(1,0,1,'intro');
INSERT INTO
  vbr_info(analysis_id,entries,entry_count) VALUES(1,X'01020304',1);
INSERT INTO
  artwork_files(track_uuid,file_index,data,mime) VALUES('track',0,X'FFD8FFD9','image/jpeg');
INSERT INTO
  analysis_files(analysis_id,kind,path,data) VALUES(1,'DAT','ANLZ.DAT',X'010203');
INSERT INTO
  catalog_files(catalog_uuid,kind,path,data,sha256,size_bytes)
  VALUES('source','pdb','export.pdb',X'040506','fixture',3);
INSERT INTO
  activities(uuid,operation,status,src_json,dest_json,created_at,applied_at)
  VALUES('activity','retag','applied','{}','{}','2026-11-29T12:00:00.000Z','2026-11-29T12:00:01.000Z');
INSERT INTO
  activity_changes(activity_uuid,change_index,action,table_name,key_json,before_json,after_json)
  VALUES('activity',0,'update','tracks','{"uuid":"track"}','{"title":"Old"}','{"title":"Track"}');
