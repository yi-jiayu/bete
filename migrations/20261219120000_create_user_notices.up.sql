create table user_notices
(
    user_id bigint                   not null,
    notice  text                     not null,
    via     text                     not null,
    sent_at timestamp with time zone not null default now(),
    primary key (user_id, notice)
);
