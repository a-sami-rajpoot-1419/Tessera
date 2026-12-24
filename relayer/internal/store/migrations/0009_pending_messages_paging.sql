-- Waiting messages, a page at a time. pending_messages returns only the oldest ones, so
-- messages that can never be delivered would in time fill its page and hide every newer
-- one. This reads on from a position in the same order. pending_messages stays for relayers
-- of the previous version.

create index messages_source_order on tessera.messages (src_chain, sent_block, id);

create function tessera_api.pending_messages_after(
  p_src_chain text, p_after_block bigint, p_after_id bytea, p_limit integer)
returns table (id bytea, dst_chain text, src_app bytea, dst_app bytea, nonce numeric,
               payload bytea, fee numeric, sent_block bigint, sent_block_time timestamptz)
language plpgsql
stable
security definer
set search_path = ''
as $$
#variable_conflict use_column
begin
  if p_limit is null or p_limit not between 1 and 1000 then
    raise exception 'limit must be between 1 and 1000' using errcode = 'TS004';
  end if;
  if p_after_block is null or p_after_id is null then
    raise exception 'a position needs a block and an id' using errcode = 'TS004';
  end if;
  return query
    select m.id::bytea, m.dst_chain::text, m.src_app::bytea, m.dst_app::bytea, m.nonce::numeric,
           m.payload, m.fee::numeric, m.sent_block::bigint, m.sent_block_time
      from tessera.messages m
     where m.src_chain = p_src_chain
       and (m.sent_block::bigint, m.id::bytea) > (p_after_block, p_after_id)
       and not exists (select 1 from tessera.message_executions e where e.id = m.id)
     order by m.sent_block, m.id
     limit p_limit;
end
$$;

call tessera_admin.seal_api();
call tessera_admin.seal_web_api();
