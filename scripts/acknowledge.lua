local p,name = ARGV[1],ARGV[2]
for i=3,#ARGV do
    local id = ARGV[i]
    if redis.call('ZREM',p..'alerts:'..name,id) == 1 then
        local root = redis.call('HGET',p..'i:'..id,'root')
        if root and root ~= id and redis.call('ZREM',p..'notices:'..name..':'..root,id) == 0 then
            -- The mention may be edited away before subscription delivery.
            local reads = p..'i:'..id..':early-reads'
            if redis.call('EXISTS',reads) == 1 then redis.call('SADD',reads,name) end
        end
    end
end
return 'ok'
