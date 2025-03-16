from telegram.ext import ConversationHandler, CallbackContext, CommandHandler, MessageHandler, filters
from telegram.constants import ParseMode, MessageOriginType
from telegram import Update, Bot
from forward_bot.utils.logger import LOGGER
from forward_bot import bot

SELECT, CONFIRM = range(2)

required_permissions = [
        "can_change_info",
        "can_delete_messages",
        "can_delete_stories",
        "can_edit_stories",
        "can_invite_users",
        "can_manage_chat",
        "can_manage_video_chats",
        "can_pin_messages",
        "can_post_stories",
        "can_promote_members",
        "can_restrict_members"
    ]

async def channel_get_data(update: Update, context: CallbackContext) -> int:
    try:
        message = update.message
        origin = message.forward_origin
        
        origin_id = 0
        origin_name = ""
        origin_last_message = 0
        
        if "t.me" not in message.text and origin.type != MessageOriginType.CHANNEL:
            await update.message.reply_text("Mohon forward data dari *Channel*, atau kirim url group yang menjadi source", parse_mode=ParseMode.MARKDOWN_V2)
            return ConversationHandler.END
        
        bot : Bot  = context.bot
        
        
        if "t.me" in message.text:
            url = message.text.removeprefix('https://t.me/').split('/')
            if len(url) != 2:
                await update.message.reply_text("Format url tidak dikenal, mohon coba ulang")
                return ConversationHandler.END
            origin_name = f"@{url[0]}"
            origin_last_message = url[1]
            
        else:
            origin_id = origin.chat.id
            origin_last_message = origin.message_id
        
        try:
            chat_admins = await bot.get_chat_administrators(chat_id=origin_id if origin_id else origin_name)
            result = True
            for admin in chat_admins:
                if admin.user.id == bot.id:
                    for perms in required_permissions:
                        if not getattr(admin, perms, False):
                            result = False
            if result == False:
                await update.message.reply_text("Pastikan bot memiliki setiap admin rights di dalam chat")
                return ConversationHandler.END
            
                
        except:
            await update.message.reply_text("Group atau Channel tidak ditemukan, pastikan bot sudah terdaftar dan memiliki admin rights")
            return ConversationHandler.END
        
        
        return ConversationHandler.END
    
    except Exception as e:
        LOGGER.error(f"Error retrieving passphrase details, {e}")
        return "Error occured, please contact administrator"


async def add_channel_command(update: Update, context: CallbackContext) -> int:
    await update.message.reply_text("Forward message dari channel yang akan dijadikan source")
    return SELECT

async def cancel_conv(update: Update, context: CallbackContext) -> int:
    await update.message.reply_text("Jadwal telah di cancel")
    return ConversationHandler.END


conv_handler =  ConversationHandler(
        entry_points=[CommandHandler('setup', add_channel_command)],
        states={
            SELECT: [MessageHandler(filters.TEXT & ~filters.COMMAND, channel_get_data)],
        },
        fallbacks=[CommandHandler('cancel', cancel_conv)]
    )

bot.add_handler(conv_handler)