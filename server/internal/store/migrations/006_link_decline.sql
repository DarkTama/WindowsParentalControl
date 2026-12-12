-- Project 5 fix C: a phone that asked to link and was not approved keeps its
-- row so the phone can say why. devices.status gains the final values
-- declined | expired | superseded (none of them has any access, like revoked);
-- decline_reason holds the admin's optional words for a declined phone.
ALTER TABLE devices ADD COLUMN decline_reason TEXT;
