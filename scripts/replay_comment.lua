-- Offline, after authenticating the journal and matching the item.
local p,id,alias = ARGV[1],ARGV[2],ARGV[3]
local item = p..'i:'..id
local author = redis.call('HGET',item,'author')
if author and not string.match(author,'^ghost%-') and redis.call('HGET',item,'root') ~= id then
    local call = redis.call
    detachComment(p,id,author,alias)
    if ARGV[4] == 'delete' then
        local sub,root,status,parent = unpack(call('HMGET',item,'sub','root','status','parent'))
        if status == 'live' then call('HINCRBY',p..'i:'..root,'count',-1) end
        removeReply(p,sub,parent,id)
        call('ZREM',p..'check',id)
        call('ZREM',p..'check:'..sub,id)
        call('ZREM',p..'screen',id)
        call('DEL',p..'reports:'..id,p..'reported-version:'..id,p..'reasons:'..id)
        call('HDEL',item,'author','replacement','community_tags','review','reports')
        call('HSET',item,'status','deleted')
        call('ZADD',p..'purge',0,id)
    end
end
return 'ok'
